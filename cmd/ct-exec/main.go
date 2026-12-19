// Command ct-exec is the Execution Node: it dials communitytokens.org and runs approved tool
// plugins in a WebAssembly sandbox on this computer (ADR 0017). Its logic lives in
// internal/execnode.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/past5/communitytokens.org/internal/execnode"
)

const usage = `ct-exec runs approved tool plugins for communitytokens.org on this computer.

Usage:
  ct-exec enroll --server URL   read the node token from standard input and save the configuration
  ct-exec enable NAME           switch a plugin on
  ct-exec disable NAME          switch a plugin off: it applies on the next call
  ct-exec secret NAME           read a secret's value from standard input and save it
  ct-exec plugins               list plugins: enabled, hash matches, secrets present
  ct-exec run                   connect and serve tool calls until Ctrl-C
  ct-exec version

Each command except version takes --dir PATH (default ~/.communitytokens/exec).
The token and secret values come from standard input, so they stay out of the
process list and the shell history.
`

// version and revision are stamped by the build with -ldflags "-X main.version=... -X
// main.revision=...", as the gateway's are.
var version, revision = "dev", "dev"

// exitConfig is the exit status of a run that stopped on a fatal error (EX_CONFIG): a changed
// gateway key, a node token the gateway does not know, or a configuration the node cannot read.
// The systemd unit's RestartPreventExitStatus names it, so the node stays stopped until its
// operator re-enrols.
const exitConfig = 78

// runNode serves tool calls; tests stand in for it.
var runNode = execnode.Run

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop() // a second Ctrl-C ends the program at once
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// argCount is how many positional arguments each command takes.
var argCount = map[string]int{"enroll": 0, "enable": 1, "disable": 1, "secret": 1, "plugins": 0, "run": 0}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "help", "-h", "-help", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	case "version", "--version":
		_, _ = fmt.Fprintf(stdout, "ct-exec %s (%s)\n", version, revision)
		return 0
	}
	want, ok := argCount[cmd]
	if !ok {
		_, _ = fmt.Fprintf(stderr, "ct-exec: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	fs := flag.NewFlagSet("ct-exec "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "the node's `directory` (default ~/.communitytokens/exec)")
	server := new(string)
	if cmd == "enroll" {
		fs.StringVar(server, "server", "", "the gateway's `URL`, such as https://communitytokens.org")
	}
	pos, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	if len(pos) != want {
		_, _ = fmt.Fprintf(stderr, "ct-exec %s: takes %d argument(s)\n\n%s", cmd, want, usage)
		return 2
	}
	if *dir == "" {
		if *dir, err = execnode.DefaultDir(); err != nil {
			_, _ = fmt.Fprintf(stderr, "ct-exec: finding the home directory: %v\n", err)
			return 1
		}
	}
	if err := do(ctx, cmd, pos, *dir, *server, stdin, stdout); err != nil {
		_, _ = fmt.Fprintf(stderr, "ct-exec %s: %v\n", cmd, err)
		if errors.Is(err, execnode.ErrFatal) {
			return exitConfig
		}
		return 1
	}
	return 0
}

// parseArgs parses flags anywhere among the arguments and returns the positional ones.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func do(ctx context.Context, cmd string, pos []string, dir, server string, stdin io.Reader, stdout io.Writer) error {
	switch cmd {
	case "enroll":
		token, err := readLine(stdin)
		if err != nil {
			return err
		}
		if err := execnode.Enroll(dir, server, token); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "enrolled with %s; the gateway's key is pinned at the first connection\n", strings.TrimRight(server, "/"))
	case "enable":
		was, err := execnode.Enable(dir, pos[0])
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "plugin %s %s\n", pos[0], map[bool]string{true: "was already on", false: "switched on"}[was])
	case "disable":
		was, err := execnode.Disable(dir, pos[0])
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "plugin %s %s\n", pos[0], map[bool]string{true: "switched off; it applies on the next call", false: "was not on"}[was])
	case "secret":
		value, err := readLine(stdin)
		if err != nil {
			return err
		}
		if err := execnode.SetSecret(dir, pos[0], value); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "secret %s saved\n", pos[0])
	case "plugins":
		return listPlugins(dir, stdout)
	case "run":
		return runNode(ctx, execnode.Env{Dir: dir, Version: version, Out: stdout})
	}
	return nil
}

// readLine reads the first line of r, without its line ending.
func readLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("reading standard input failed")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func listPlugins(dir string, stdout io.Writer) error {
	c, err := execnode.LoadConfig(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	secrets, err := execnode.LoadSecrets(dir)
	if err != nil {
		return err
	}
	list, err := execnode.ListPlugins(dir, c.Enabled, secrets)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "PLUGIN\tENABLED\tHASH MATCHES\tSECRETS PRESENT")
	yes := map[bool]string{true: "yes", false: "no"}
	for _, p := range list {
		hash, secretsCol := "no", "-"
		if p.Manifest {
			hash, secretsCol = yes[p.HashOK], "yes"
		}
		// A secret is present when it has a value the checked fetch takes, as a load requires.
		absent := slices.Clone(p.Missing)
		for _, s := range p.Refused {
			absent = append(absent, s+": refused")
		}
		if len(absent) > 0 {
			secretsCol = "no (" + strings.Join(absent, ", ") + ")"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, yes[p.Enabled], hash, secretsCol)
	}
	return tw.Flush()
}
