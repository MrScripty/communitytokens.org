// Command ct-agent shares a model on this computer through communitytokens.org.
//
//	ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME] [--no-save-token]
//	                     [--token-stdin | --token-fd N] [--engine-key-fd N] [--json] [--config PATH]
//	ct-agent configure [--engine URL] [--model NAME] [--engine-key-fd N] [--json] [--config PATH]
//	ct-agent run [--keep-alive DURATION] [--rescan-every DURATION] [--token-stdin | --token-fd N]
//	             [--engine-key-fd N] [--events json] [--drain-timeout DURATION] [--config PATH]
//	ct-agent status [--json] [--config PATH]
//	ct-agent version [--json]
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
	"github.com/past5/communitytokens.org/internal/agent/event"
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
                                                       SIGHUP makes it read the engine's models again;
                                                       --rescan-every DURATION also reads them on an
                                                       interval, for engines that tell no one (off by default)
  ct-agent status                                      show the box, the engine and whether the box is online
  ct-agent version

Each command takes --config PATH (default ~/.communitytokens/config.json).

For a program that runs ct-agent:
  enroll, configure, status and version take --json: standard output holds JSON lines, the last one
  the result or an error with a stable code, and nothing is asked (enroll and configure need --model).
  run takes --events json: one JSON line per event on standard output, human lines on standard error.
  On SIGTERM, run lets the calls in flight finish, up to --drain-timeout DURATION (default 30s),
  and answers new calls with 503; Ctrl-C or a second signal stops them at once.

A program that supervises ct-agent can keep the box token out of config.json: enroll
--no-save-token prints the token once, on a line that starts with "ct-box-token: " (with --json,
in the enrolled line's box_token), and run --token-stdin or --token-fd N reads it from the first
line of standard input or of descriptor N at each start.

enroll, configure and run take --engine-key-fd N on macOS and Linux: a supervisor whose engine
wants a key passes it on the first line of inherited descriptor N. ct-agent sends it as a bearer
token to the engine alone, and never prints or saves it; enroll and configure need --engine with it.
`

// runAgent serves the box; tests stand in for it.
var runAgent = agent.Run

// termDrain closes when SIGTERM asks run to drain; main sets it, and nil never closes.
var termDrain <-chan struct{}

// defaultOpenTTY opens the terminal enroll and configure ask on; openTTY is it, and tests stand in.
func defaultOpenTTY() (*os.File, error) { return os.Open("/dev/tty") }

var openTTY = defaultOpenTTY

// enrollAgent enrolls this computer; tests stand in for it.
var enrollAgent = agent.Enroll

// stdin is where --token-stdin reads; nil is os.Stdin. Tests stand in for it.
var stdin io.Reader

var synopsis = map[string]string{
	"enroll": "ct-agent enroll CODE [--server URL] [--engine URL] [--model NAME] [--no-save-token] " +
		"[--token-stdin | --token-fd N] [--engine-key-fd N] [--json] [--config PATH]",
	"configure": "ct-agent configure [--engine URL] [--model NAME] [--engine-key-fd N] [--json] [--config PATH]",
	"run": "ct-agent run [--keep-alive DURATION] [--rescan-every DURATION] [--token-stdin | --token-fd N] " +
		"[--engine-key-fd N] [--events json] [--drain-timeout DURATION] [--config PATH]",
	"status": "ct-agent status [--json] [--config PATH]",
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	drain := make(chan struct{})
	termDrain = drain
	go watchSignals(sigs, len(os.Args) > 1 && os.Args[1] == "run", drain, cancel, func() { signal.Stop(sigs) })
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// watchSignals turns signals into stops. Ctrl-C stops at once (cancel). SIGTERM closes drain when
// drains is set, as for run, which then lets its calls in flight finish; a signal after that stops
// at once. Other commands stop at once on SIGTERM too. After cancel the signals take their default
// action again (reset), so one more ends the program at once.
func watchSignals(sigs <-chan os.Signal, drains bool, drain chan<- struct{}, cancel, reset func()) {
	s := <-sigs
	if drains && s == syscall.SIGTERM {
		close(drain)
		<-sigs
	}
	cancel()
	reset()
}

// wantsJSON reports whether args ask for JSON output, read before the flags are parsed, so an
// error in the flags themselves comes back as JSON too.
func wantsJSON(args []string) bool {
	for i, a := range args {
		switch a {
		case "--json", "-json", "--json=true", "-json=true", "--events=json", "-events=json":
			return true
		case "--events", "-events":
			if i+1 < len(args) && args[i+1] == "json" {
				return true
			}
		}
	}
	return false
}

// failure ends a command that failed. Without JSON it returns human, the exit code the command
// always had. With JSON it writes the error line, with err's stable code, and returns that code's
// exit code.
func failure(w *event.Writer, cmd, code, msg string, human int) int {
	if w == nil {
		return human
	}
	exit := event.ExitCode(code)
	_ = w.Write(&event.Failure{Command: cmd, Error: code, Message: msg, ExitCode: exit})
	return exit
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var w *event.Writer
	if wantsJSON(args) {
		w = event.NewWriter(stdout, nil)
	}
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, args := args[0], args[1:]
	usageFailure := func(msg string) int { return failure(w, cmd, event.CodeUsage, msg, 2) }
	switch cmd {
	case "help", "-h", "-help", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	case "version", "--version":
		if w != nil {
			_ = w.Write(&event.Version{Version: agent.Version, Revision: agent.Revision})
			return 0
		}
		_, _ = fmt.Fprintf(stdout, "ct-agent %s (%s)\n", agent.Version, agent.Revision)
		return 0
	case "enroll", "configure", "run", "status":
	default:
		_, _ = fmt.Fprintf(stderr, "ct-agent: unknown command %q\n\n%s", cmd, usage)
		return usageFailure(fmt.Sprintf("unknown command %q", cmd))
	}

	fs := flag.NewFlagSet("ct-agent "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if slices.ContainsFunc(args, func(a string) bool { return a == "-h" || a == "-help" || a == "--help" }) {
		fs.SetOutput(stdout)
	}
	configPath := fs.String("config", "", "configuration `file` (default ~/.communitytokens/config.json)")
	server, engineURL := new(string), new(string)
	var models []string
	jsonFlag := new(bool)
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
	if cmd == "enroll" || cmd == "configure" || cmd == "status" {
		fs.BoolVar(jsonFlag, "json", false, "write JSON lines on standard output, the last one the result or an error with a stable code; "+
			"human text goes to standard error, and nothing is asked")
	}
	keepAlive, rescanEvery := new(time.Duration), new(time.Duration)
	slots := new(int)
	allowTools := new(bool)
	allowEndpointsRaw := new(string)
	vouchedOnly := new(bool)
	engineKeyFD := new(int)
	events := new(string)
	drainTimeout := new(time.Duration)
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
		fs.DurationVar(rescanEvery, "rescan-every", 0,
			"also read the engine's models on this interval, such as 30s or 5m, and share the configured ones it lists; "+
				"for engines that tell no one their models changed. Off when left out; SIGHUP rescans at once on Linux and macOS")
		fs.IntVar(slots, "slots", 0, "maximum concurrent calls relayed to this box (1 for image or audio GPUs, 2 for chat; 0 uses the gateway default)")
		fs.StringVar(events, "events", "", "`json` writes one JSON line per event on standard output (starting, engine_detected, "+
			"engine_lost, connected, models_changed, disconnected, call, shutting_down, stopped, error) and moves the human lines to standard error")
		fs.DurationVar(drainTimeout, "drain-timeout", agent.DefaultDrainTimeout,
			"after SIGTERM, how long the calls in flight may finish before run stops them; new calls get 503 meanwhile")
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
		return usageFailure(err.Error())
	}
	// The flags decide: --json=false, say, turns the JSON lines off again.
	w = nil
	if *jsonFlag || *events == "json" {
		w = event.NewWriter(stdout, nil)
	}
	bad := func(msg string) int {
		_, _ = fmt.Fprintf(stderr, "ct-agent: %s\n", msg)
		fs.Usage()
		return failure(w, cmd, event.CodeUsage, msg, 2)
	}
	if *events != "" && *events != "json" {
		return bad("--events takes json")
	}
	if *keepAlive < 0 {
		return bad("--keep-alive must be 0 or more, such as 30m or 2h")
	}
	if isSet(fs, "rescan-every") && *rescanEvery <= 0 {
		return bad("--rescan-every must be more than 0, such as 30s or 5m; leave it out to rescan only on SIGHUP")
	}
	if *slots < 0 || *slots > 2 {
		return bad("--slots must be between 0 and 2")
	}
	if *drainTimeout < 0 {
		return bad("--drain-timeout must be 0 or more, such as 30s or 2m")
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
		return bad(epErr.Error())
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
		return bad(msg)
	}
	want := map[string]int{"enroll": 1, "configure": 0, "run": 0, "status": 0}[cmd]
	if len(pos) != want {
		_, _ = fmt.Fprintf(stderr, "Usage: %s\n", synopsis[cmd])
		return failure(w, cmd, event.CodeUsage, "Usage: "+synopsis[cmd], 2)
	}
	if w != nil && (cmd == "enroll" || cmd == "configure") && len(models) == 0 {
		return bad("--json needs --model NAME (or all): with --json ct-agent asks nothing")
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
		return failure(w, cmd, event.CodeUsage, err.Error(), 1)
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
		Events:            w,
		Token:             token,
		NoSaveToken:       *noSaveToken,
		EngineKey:         engineKey,
	}
	if w != nil { // standard output holds the JSON lines alone
		env.Out = stderr
	}
	// ask is where enroll and configure read their answers: the terminal, unless --json asks nothing.
	ask := func() (io.Reader, func()) {
		if w != nil {
			return nil, func() {}
		}
		return promptInput(os.Stdin, openTTY)
	}
	switch cmd {
	case "enroll":
		in, done := ask()
		env.In = in
		err = enrollAgent(ctx, env, pos[0], *server, modelArg)
		done()
	case "configure":
		in, done := ask()
		env.In = in
		err = agent.Configure(ctx, env, modelArg)
		done()
	case "run":
		env.Drain, env.DrainTimeout = termDrain, *drainTimeout
		env.Rescan = rescanSignal(ctx)
		err = runAgent(ctx, env)
	case "status":
		err = agent.Status(ctx, env)
		if errors.Is(err, agent.ErrNotEnrolled) {
			return failure(w, cmd, event.CodeNotEnrolled, err.Error(), 1) // Status said why
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ct-agent:", err)
		return failure(w, cmd, agent.ErrorCode(err), err.Error(), 1)
	}
	return 0
}

// rescanSignal turns SIGHUP into a rescan of the engine's model list: a program that loads and
// unloads the engine's models sends it after a change. Signals that come while a rescan waits
// count as one.
func rescanSignal(ctx context.Context) <-chan struct{} {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP)
	out := make(chan struct{}, 1)
	go func() {
		defer signal.Stop(sig)
		for {
			select {
			case <-ctx.Done():
				return
			case <-sig:
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

// isSet reports whether the command line passed the flag name.
func isSet(fs *flag.FlagSet, name string) (set bool) {
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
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
