// Command ct-agent shares a model on this computer through communitytokens.org.
//
//	ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME] [--no-save-token]
//	                     [--token-stdin | --token-fd N] [--engine-key-fd N] [--config PATH]
//	ct-agent configure [--engine URL] [--model NAME] [--engine-key-fd N] [--config PATH]
//	ct-agent run [--keep-alive DURATION] [--rescan-every DURATION] [--token-stdin | --token-fd N]
//	             [--engine-key-fd N] [--config PATH]
//	ct-agent status [--config PATH]
package main

import (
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
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

const usage = `ct-agent shares a model on this computer through communitytokens.org.
It forwards only to an engine bound on loopback (127.0.0.1 or ::1) on this computer.

Usage:
  ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME]
                  [--no-save-token] [--token-stdin | --token-fd N]
                                                       enroll this computer with the code from the page
  ct-agent configure [--engine URL] [--model NAME]     update the saved engine and model without a new code
  ct-agent run [--keep-alive DURATION] [--token-stdin | --token-fd N]
                                                       serve the box until Ctrl-C; for models ct-agent serves
                                                       through Ollama's native chat, Ollama keeps them
                                                       loaded DURATION after each call (default 30m);
                                                       --rescan-every DURATION reads the engine's models
                                                       again on that interval (default 30s; 0 turns it off)
  ct-agent status                                      show the box, the engine and whether the box is online
  ct-agent version

Each command takes --config PATH (default ~/.communitytokens/config.json).

A program that supervises ct-agent can keep the box token out of config.json: enroll
--no-save-token prints the token once, on a line that starts with "ct-box-token: ", and
run --token-stdin or --token-fd N reads it from the first line of standard input or of
descriptor N at each start.

enroll, configure and run take --engine-key-fd N on macOS and Linux: a supervisor whose engine
wants a key passes it on the first line of inherited descriptor N. ct-agent sends it as a bearer
token to the engine alone, and never prints or saves it; enroll and configure need --engine with it.
`

// runAgent serves the box; tests stand in for it.
var runAgent = agent.Run

// defaultRescanEvery is how often run reads the engine's models when --rescan-every is left out: a
// model loaded or unloaded shows on the box within it, for one loopback read of /v1/models.
const defaultRescanEvery = 30 * time.Second

// enrollAgent enrolls this computer; tests stand in for it.
var enrollAgent = agent.Enroll

// stdin is where --token-stdin reads; nil is os.Stdin. Tests stand in for it.
var stdin io.Reader

var synopsis = map[string]string{
	"enroll": "ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME] [--no-save-token] " +
		"[--token-stdin | --token-fd N] [--engine-key-fd N] [--config PATH]",
	"configure": "ct-agent configure [--engine URL] [--model NAME] [--engine-key-fd N] [--config PATH]",
	"run": "ct-agent run [--keep-alive DURATION] [--rescan-every DURATION] [--token-stdin | --token-fd N] " +
		"[--engine-key-fd N] [--config PATH]",
	"status": "ct-agent status [--config PATH]",
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop() // a second Ctrl-C ends the program at once
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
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
		_, _ = fmt.Fprintf(stdout, "ct-agent %s (%s)\n", agent.Version, agent.Revision)
		return 0
	case "enroll", "configure", "run", "status":
	default:
		_, _ = fmt.Fprintf(stderr, "ct-agent: unknown command %q\n\n%s", cmd, usage)
		return 2
	}

	fs := flag.NewFlagSet("ct-agent "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if slices.ContainsFunc(args, func(a string) bool { return a == "-h" || a == "-help" || a == "--help" }) {
		fs.SetOutput(stdout)
	}
	configPath := fs.String("config", "", "configuration `file` (default ~/.communitytokens/config.json)")
	server, engineURL := new(string), new(string)
	var models []string
	if cmd == "enroll" {
		fs.StringVar(server, "server", agent.DefaultServer, "the gateway's `URL`")
	}
	if cmd == "enroll" || cmd == "configure" {
		fs.StringVar(engineURL, "engine", "", "local loopback `port or URL` on 127.0.0.1 or ::1 (for example 8080 or http://127.0.0.1:8080)")
		fs.Func("model", "the `model` (or comma-separated models, or all: every model the engine serves, now and later) to share; may be repeated; without it ct-agent lists the engine's models and asks", func(v string) error {
			models = append(models, v)
			return nil
		})
	}
	keepAlive, rescanEvery := new(time.Duration), new(time.Duration)
	slots := new(int)
	allowTools := new(bool)
	allowEndpointsRaw := new(string)
	vouchedOnly := new(bool)
	engineKeyFD := new(int)
	if cmd == "enroll" || cmd == "configure" || cmd == "run" {
		fs.IntVar(engineKeyFD, "engine-key-fd", -1, "read the engine's key from the first line of inherited file `descriptor` N "+
			"(macOS and Linux) and send it to the engine alone as a bearer token; never printed or saved")
		fs.BoolVar(allowTools, "allow-tools", false, "allow client-side OpenAI tool-calling fields (tools, tool_choice, functions, function_call); off by default")
		fs.StringVar(allowEndpointsRaw, "allow-endpoints", "", "comma-separated endpoints to relay (subset of chat,images,speech,transcriptions,videos, or all)")
		fs.BoolVar(vouchedOnly, "vouched-only", false, "accept calls only from community-vouched consumer keys or enrolled box owners")
	}
	tokenStdin, tokenFD, noSaveToken := new(bool), new(int), new(bool)
	if cmd == "enroll" || cmd == "run" {
		fs.BoolVar(tokenStdin, "token-stdin", false, "read the box token from the first line of standard input; "+
			"for a supervisor that keeps the token out of config.json")
		fs.IntVar(tokenFD, "token-fd", -1, "read the box token from the first line of inherited file `descriptor` N "+
			"(macOS and Linux), then close it")
	}
	if cmd == "enroll" {
		fs.BoolVar(noSaveToken, "no-save-token", false, "save config.json without the box token and print the token once, "+
			"on a line that starts with \"ct-box-token: \", for a supervisor to keep")
	}
	if cmd == "run" {
		fs.DurationVar(keepAlive, "keep-alive", agent.DefaultKeepAlive,
			"for models ct-agent serves through Ollama's native chat (Ollama models that think), how long Ollama keeps them "+
				"loaded after each call, such as 30m or 2h; 0 leaves Ollama's own setting. The start lines say which models it "+
				"reaches; other models keep the engine's own setting")
		fs.DurationVar(rescanEvery, "rescan-every", defaultRescanEvery,
			"read the engine's models again on this interval, such as 30s or 5m, and share the configured ones it lists "+
				"now, for engines that tell no one their models changed; 0 turns it off")
		fs.IntVar(slots, "slots", 0, "maximum concurrent calls relayed to this box (1 for image or audio GPUs, 2 for chat; 0 uses the gateway default)")
	}
	fs.Usage = func() {
		_, _ = fmt.Fprintf(fs.Output(), "Usage: %s\n\n", synopsis[cmd])
		fs.PrintDefaults()
	}
	pos, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	if *keepAlive < 0 {
		_, _ = fmt.Fprintf(stderr, "ct-agent: --keep-alive must be 0 or more, such as 30m or 2h\n")
		fs.Usage()
		return 2
	}
	if *rescanEvery < 0 {
		_, _ = fmt.Fprintf(stderr, "ct-agent: --rescan-every must be 0 or more, such as 30s or 5m; 0 turns it off\n")
		fs.Usage()
		return 2
	}
	if *slots < 0 || *slots > 2 {
		_, _ = fmt.Fprintf(stderr, "ct-agent: --slots must be between 0 and 2\n")
		fs.Usage()
		return 2
	}
	var allowToolsSet, allowEndpointsSet, vouchedOnlySet, tokenFDSet, engineKeyFDSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "token-fd":
			tokenFDSet = true
		case "engine-key-fd":
			engineKeyFDSet = true
		case "allow-tools":
			allowToolsSet = true
		case "allow-endpoints":
			allowEndpointsSet = true
		case "vouched-only":
			vouchedOnlySet = true
		}
	})
	allowEndpoints, epErr := parseEndpointsFlag(*allowEndpointsRaw)
	if epErr != nil {
		_, _ = fmt.Fprintf(stderr, "ct-agent: %v\n", epErr)
		fs.Usage()
		return 2
	}
	msg := ""
	switch {
	case *tokenStdin && tokenFDSet:
		msg = "pass the box token with one of --token-stdin and --token-fd"
	case tokenFDSet:
		msg = fdFlagProblem("--token-fd", *tokenFD)
	}
	if msg == "" && engineKeyFDSet {
		msg = fdFlagProblem("--engine-key-fd", *engineKeyFD)
	}
	if msg != "" {
		_, _ = fmt.Fprintf(stderr, "ct-agent: %s\n", msg)
		fs.Usage()
		return 2
	}
	want := map[string]int{"enroll": 1, "configure": 0, "run": 0, "status": 0}[cmd]
	if len(pos) != want {
		_, _ = fmt.Fprintf(stderr, "Usage: %s\n", synopsis[cmd])
		return 2
	}
	// Secrets from a supervisor go to the agent in memory only (ADR 0021, ADR 0022).
	var token, engineKey string
	switch {
	case *tokenStdin:
		in := stdin
		if in == nil {
			in = os.Stdin
		}
		token, err = boxTokenSecret.read(in, "--token-stdin", "standard input")
	case tokenFDSet:
		token, err = boxTokenSecret.readFD(*tokenFD, "--token-fd")
	}
	if err == nil && engineKeyFDSet {
		engineKey, err = engineKeySecret.readFD(*engineKeyFD, "--engine-key-fd")
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ct-agent:", err)
		return 1
	}
	modelArg := strings.Join(models, ",")
	env := agent.Env{
		ConfigPath:        *configPath,
		Out:               stdout,
		EngineURL:         *engineURL,
		KeepAlive:         *keepAlive,
		RescanEvery:       *rescanEvery,
		Slots:             *slots,
		AllowTools:        *allowTools,
		AllowToolsSet:     allowToolsSet,
		AllowEndpoints:    allowEndpoints,
		AllowEndpointsSet: allowEndpointsSet,
		VouchedOnly:       *vouchedOnly,
		VouchedOnlySet:    vouchedOnlySet,
		Token:             token,
		NoSaveToken:       *noSaveToken,
		EngineKey:         engineKey,
	}
	switch cmd {
	case "enroll":
		in, done := promptInput(os.Stdin, func() (*os.File, error) { return os.Open("/dev/tty") })
		env.In = in
		err = enrollAgent(ctx, env, pos[0], *server, modelArg)
		done()
	case "configure":
		in, done := promptInput(os.Stdin, func() (*os.File, error) { return os.Open("/dev/tty") })
		env.In = in
		err = agent.Configure(ctx, env, modelArg)
		done()
	case "run":
		err = runAgent(ctx, env)
	case "status":
		err = agent.Status(ctx, env)
		if errors.Is(err, agent.ErrNotEnrolled) {
			return 1 // Status said why
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ct-agent:", err)
		return 1
	}
	return 0
}

// parseArgs parses flags wherever they appear, so "enroll CODE --model NAME" works as well as
// "enroll --model NAME CODE". It returns the other arguments in order.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

// promptInput is where enroll reads the answer to "Share which model?": the terminal, which
// openTTY opens, whatever standard input is. "curl ... | sh" leaves the rest of the script on
// standard input, so install.sh runs enroll with standard input from /dev/null, a character device
// that is no terminal. Without a terminal it is standard input when that is a character device
// other than /dev/null, and otherwise nil: enroll then shares model 1. done closes the terminal
// it opened; it leaves standard input open.
func promptInput(stdin *os.File, openTTY func() (*os.File, error)) (in io.Reader, done func()) {
	if tty, err := openTTY(); err == nil {
		return tty, func() { _ = tty.Close() }
	}
	keep := func() {}
	fi, err := stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil, keep
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return nil, keep
	}
	return stdin, keep
}

// parseEndpointsFlag validates --allow-endpoints: empty or "all" clears restrictions; otherwise
// every comma-separated token must be a known capability (chat, images, speech, transcriptions, videos).
func parseEndpointsFlag(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "all") {
		return nil, nil
	}
	var out []string
	for _, part := range strings.Split(trimmed, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if len(proto.NormalizeCapabilities([]string{p})) == 0 {
			return nil, fmt.Errorf("--allow-endpoints: unknown endpoint %q (choose from chat, images, speech, transcriptions, videos, or all)", p)
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--allow-endpoints: specify at least one endpoint (chat, images, speech, transcriptions, videos, or all)")
	}
	return proto.NormalizeCapabilities(out), nil
}
