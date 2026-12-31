//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
	"golang.org/x/sys/unix"
)

const leaveOwnerKey = "ctk_abcdefghijklmnopqrstuvwxyz234567"

// screen is an output other goroutines read while a command writes it.
type screen struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// within reports whether ok holds before limit has passed.
func within(limit time.Duration, ok func() bool) bool {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	late := time.After(limit)
	for !ok() {
		select {
		case <-tick.C:
		case <-late:
			return false
		}
	}
	return true
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	if !within(10*time.Second, ok) {
		t.Fatalf("timed out waiting for %s", what)
	}
}

func openTTYEnd(t *testing.T, name string) *os.File {
	t.Helper()
	tty, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0) //nolint:gosec // G304: the other end of the pseudo-terminal the test opened
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return tty
}

// person types at a pseudo-terminal that stands in for ct-agent's own, and shows what it echoes.
type person struct {
	t        *testing.T
	keyboard *os.File
	tty      *os.File
	shown    *screen
}

func newPerson(t *testing.T) *person {
	t.Helper()
	keyboard, tty := openPTY(t)
	p := &person{t: t, keyboard: keyboard, tty: tty, shown: &screen{}}
	go func() { _, _ = io.Copy(p.shown, keyboard) }()
	terminal = func() (*os.File, error) { return os.OpenFile(tty.Name(), os.O_RDONLY|unix.O_NOCTTY, 0) }
	t.Cleanup(func() { terminal = openTerminal })
	return p
}

// echoes reports whether the terminal shows what is typed.
func (p *person) echoes() bool {
	p.t.Helper()
	tio, err := unix.IoctlGetTermios(int(p.tty.Fd()), getTermios)
	if err != nil {
		p.t.Fatal(err)
	}
	return tio.Lflag&unix.ECHO != 0
}

// answer waits for prompt on out, and for the terminal to show or hide typing as hidden says, then
// types line.
func (p *person) answer(out *screen, prompt, line string, hidden bool) {
	p.t.Helper()
	eventually(p.t, prompt+" in "+out.String(), func() bool { return strings.Contains(out.String(), prompt) && p.echoes() != hidden })
	if _, err := io.WriteString(p.keyboard, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

// leaveSite is a gateway with one box, sevslaptop. It counts the agents connected when a leave comes.
func leaveSite(t *testing.T) (url string, connectedAtLeave func() int) {
	t.Helper()
	var mu sync.Mutex
	connected, atLeave := 0, -1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/agent/connect":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = ws.CloseNow() }()
			codec := proto.NewCodec(ws)
			if _, err := codec.Recv(r.Context()); err != nil {
				return
			}
			mu.Lock()
			connected++
			mu.Unlock()
			_ = codec.Send(r.Context(), proto.Frame{T: "welcome", Header: map[string]string{"box": "sevslaptop"}})
			for err == nil {
				_, err = codec.Recv(r.Context())
			}
			mu.Lock()
			connected--
			mu.Unlock()
		case "/api/boxes/sevslaptop/leave":
			var body struct {
				BoxToken string `json:"box_token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if r.Header.Get("Authorization") != "Bearer "+leaveOwnerKey || body.BoxToken != "ctt_test" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			within(5*time.Second, func() bool { // the read of a socket that has closed may take a moment
				mu.Lock()
				defer mu.Unlock()
				atLeave = connected
				return connected == 0
			})
			_, _ = io.WriteString(w, `{"box":"sevslaptop","left":true,"already_left":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() int {
		mu.Lock()
		defer mu.Unlock()
		return atLeave
	}
}

// homeWithBox makes a temporary HOME whose ~/.communitytokens holds what enrolling leaves there.
func homeWithBox(t *testing.T, server, engine string) (home, folder string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	folder = filepath.Join(home, ".communitytokens")
	if err := agent.SaveConfig(filepath.Join(folder, "config.json"), agent.Config{Server: server, Box: "sevslaptop", Token: "ctt_test",
		Models: []string{"qwen2.5:0.5b"}, EngineBaseURL: engine}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bin/ct-agent", "bin/SHA256SUMS", "config.json.lock"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, folder
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there: %v", path, err)
	}
}

// stubModels is an engine that lists one model, and returns its address.
func stubModels(t *testing.T) string {
	t.Helper()
	eng := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen2.5:0.5b","object":"model"}]}`)
	}))
	t.Cleanup(eng.Close)
	return eng.URL
}

const leaveRunEnv = "CT_AGENT_LEAVE_RUN"

// serveBox starts ct-agent run in a process of its own for the box in home, and returns once the box
// is online. said is its output, and ended gets how it ended.
func serveBox(t *testing.T, home string) (said *screen, ended chan error) {
	t.Helper()
	serving := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLeaveAndUninstallEmptyTheHome$") //nolint:gosec // G204: the test binary runs itself
	serving.Env = append(os.Environ(), leaveRunEnv+"=1", "HOME="+home)
	said = &screen{}
	serving.Stdout, serving.Stderr = said, said
	if err := serving.Start(); err != nil {
		t.Fatal(err)
	}
	ended = make(chan error, 1)
	go func() { ended <- serving.Wait() }()
	t.Cleanup(func() { _ = serving.Process.Kill() })
	eventually(t, "the agent online", func() bool { return strings.Contains(said.String(), "sevslaptop is online") })
	return said, ended
}

// TestLeaveAndUninstallEmptyTheHome: ct-agent leave, typed at a terminal under a temporary HOME, and
// ct-agent uninstall each end with ~/.communitytokens gone. The terminal hides the owner key and
// shows the rest. Leave stops the ct-agent run that serves the box before it asks the gateway, and
// that run ends cleanly, so launchd and systemd leave it stopped.
func TestLeaveAndUninstallEmptyTheHome(t *testing.T) {
	if os.Getenv(leaveRunEnv) == "1" {
		os.Args = []string{"ct-agent", "run", "--no-preload"}
		main()
		return
	}
	t.Run("leave", func(t *testing.T) {
		server, connectedAtLeave := leaveSite(t)
		home, folder := homeWithBox(t, server, stubModels(t))
		said, ended := serveBox(t, home)

		p := newPerson(t)
		out := &screen{}
		code := make(chan int, 1)
		go func() { code <- run(t.Context(), []string{"leave"}, out, out) }()
		p.answer(out, "Owner key of sevslaptop", leaveOwnerKey, true)
		p.answer(out, "Type the box's name", "sevslaptop", false)
		p.answer(out, "[y/N]", "y", false)
		if c := <-code; c != 0 {
			t.Fatalf("ct-agent leave: exit %d\n%s", c, out)
		}
		gone(t, folder)
		if n := connectedAtLeave(); n != 0 {
			t.Errorf("%d agents were connected when the leave reached the gateway, want 0", n)
		}
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("the run ended with %v, want exit 0\n%s", err, said)
			}
		case <-time.After(10 * time.Second):
			t.Error("the run is still up")
		}
		eventually(t, "the terminal's echo", func() bool { return strings.Contains(p.shown.String(), "sevslaptop") })
		if strings.Contains(p.shown.String()+out.String(), leaveOwnerKey) {
			t.Error("the owner key was shown")
		}
	})
	t.Run("uninstall", func(t *testing.T) {
		_, folder := homeWithBox(t, "https://communitytokens.org", "http://127.0.0.1:9")
		var out bytes.Buffer
		if code := run(t.Context(), []string{"uninstall", "--yes"}, &out, &out); code != 0 {
			t.Fatalf("ct-agent uninstall: exit %d\n%s", code, out.String())
		}
		gone(t, folder)
	})
}

// TestLeaveRefusedSaysHowToServeAgain: leave stops the agent before it asks the gateway, so when the
// gateway refuses the owner key, it says that the agent was stopped and gives the command that starts
// it again. The files stay.
func TestLeaveRefusedSaysHowToServeAgain(t *testing.T) {
	server, _ := leaveSite(t)
	home, folder := homeWithBox(t, server, stubModels(t))
	_, ended := serveBox(t, home)
	p := newPerson(t)
	out := &screen{}
	code := make(chan int, 1)
	go func() { code <- run(t.Context(), []string{"leave"}, out, out) }()
	p.answer(out, "Owner key of sevslaptop", "ctk_wrong", true)
	p.answer(out, "Type the box's name", "sevslaptop", false)
	if c := <-code; c != 1 {
		t.Fatalf("exit %d, want 1\n%s", c, out)
	}
	if err := <-ended; err != nil {
		t.Errorf("the run ended with %v, want exit 0", err)
	}
	for _, want := range []string{"files are as they were", "ct-agent run was stopped. To share this computer again:", " run\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("leave does not say %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "config.json")); err != nil {
		t.Error(err)
	}
}

// TestLeaveStoppedAtTheKeyPrompt: Ctrl-C at the hidden prompt ends leave, puts the terminal's echo
// back, and leaves the files and the box alone.
func TestLeaveStoppedAtTheKeyPrompt(t *testing.T) {
	server, connectedAtLeave := leaveSite(t)
	_, folder := homeWithBox(t, server, "http://127.0.0.1:9")
	p := newPerson(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	out := &screen{}
	code := make(chan int, 1)
	go func() { code <- run(ctx, []string{"leave"}, out, out) }()
	eventually(t, "the hidden prompt", func() bool { return strings.Contains(out.String(), "Owner key of") && !p.echoes() })
	stop() // as main does on Ctrl-C
	select {
	case c := <-code:
		if c != 1 {
			t.Errorf("exit %d, want 1\n%s", c, out)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("leave is still waiting for the key")
	}
	if !p.echoes() {
		t.Error("the terminal still hides what is typed")
	}
	if _, err := os.Stat(filepath.Join(folder, "config.json")); err != nil || connectedAtLeave() != -1 {
		t.Errorf("config.json %v, leave requests seen: %v", err, connectedAtLeave() != -1)
	}
}

// TestLeaveTakesTheKeyOnATerminalAlone: with no terminal leave refuses, and a flag or an argument
// with the owner key is a usage error, so the key stays out of the shell's history. Help says what
// stays public.
func TestLeaveTakesTheKeyOnATerminalAlone(t *testing.T) {
	_, folder := homeWithBox(t, "https://communitytokens.org", "http://127.0.0.1:9")
	terminal = func() (*os.File, error) { return nil, errors.New("no terminal") }
	t.Cleanup(func() { terminal = openTerminal })
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"leave"}, 1, "on a terminal"},
		{[]string{"leave", "--owner-key", "ctk_your_key"}, 2, "flag provided but not defined: -owner-key"},
		{[]string{"leave", "ctk_your_key"}, 2, "Usage: ct-agent leave"},
		{[]string{"leave", "--help"}, 0, "Usage: ct-agent leave [--token-stdin | --token-fd N] [--config PATH]"},
	} {
		var out bytes.Buffer
		if code := run(t.Context(), tc.args, &out, &out); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%q: exit %d\n%s", tc.args, code, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "config.json")); err != nil {
		t.Error(err)
	}
	var out bytes.Buffer
	run(t.Context(), []string{"help"}, &out, &out)
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"ct-agent leave", "take the box off the network for good",
		"Leave removes the box from its gateway: ledger rows stay public under its name, and showcase pages stay published.",
		"Uninstall deletes the local files alone"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
}
