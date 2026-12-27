package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/past5/communitytokens.org/internal/privfile"
)

const testOwnerKey = "ctk_abcdefghijklmnopqrstuvwxyz234567"

// leaveGateway answers POST /api/boxes/sevslaptop/leave with answer, and keeps what it was asked.
type leaveGateway struct {
	srv  *httptest.Server
	mu   sync.Mutex
	asks []string // "Authorization body" of each request
}

func newLeaveGateway(t *testing.T, answer http.HandlerFunc) *leaveGateway {
	t.Helper()
	g := &leaveGateway{}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/boxes/sevslaptop/leave" {
			t.Errorf("the gateway got %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			BoxToken string `json:"box_token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("the request body: %v", err)
		}
		g.mu.Lock()
		g.asks = append(g.asks, r.Header.Get("Authorization")+" "+body.BoxToken)
		g.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *leaveGateway) asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asks
}

func answerJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

const leftBody = `{"box":"sevslaptop","left":true,"already_left":false}`

// leaveHome enrolls sevslaptop on server under a temporary HOME, with the service installed where
// the system has one, and returns the environment that types answers after the owner key.
func leaveHome(t *testing.T, server, answers string) (env Env, out *syncBuf, unit string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	env, out = newTestEnv(t, "")
	env.ConfigPath = filepath.Join(home, ".communitytokens", "config.json")
	env.In = strings.NewReader(answers)
	env.ReadSecret = func(context.Context) (string, error) { return testOwnerKey, nil }
	saveTestConfig(t, env, server, "http://127.0.0.1:9", "qwen4:35b-a3b")
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if err := ServiceInstall(Env{Out: &syncBuf{}}, filepath.Join(home, ".communitytokens", "bin", "ct-agent")); err != nil {
			t.Fatal(err)
		}
		var err error
		if unit, err = serviceUnitPath(runtime.GOOS, home); err != nil {
			t.Fatal(err)
		}
	}
	return env, out, unit
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// TestLeaveRemovesTheBoxThenTheFiles: leave says what goes and what stays public before it asks for
// anything, sends the owner key and the saved box token once, and removes the service and, when the
// producer says so, ~/.communitytokens. The key and the token are in none of its words.
func TestLeaveRemovesTheBoxThenTheFiles(t *testing.T) {
	g := newLeaveGateway(t, answerJSON(200, leftBody))
	env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\ny\n")
	env.ReadSecret = func(context.Context) (string, error) {
		said := strings.Join(strings.Fields(out.String()), " ")
		for _, want := range []string{"sevslaptop", g.srv.URL, "cannot be undone", "Ledger rows stay public under the name sevslaptop",
			"Showcase pages stay published", "from then on that key needs a vouch to change them", "owner key keeps working as an ordinary key", "anyone with an invite can enroll it"} {
			if !strings.Contains(said, want) {
				t.Errorf("before it asks for the key, leave has not said %q:\n%s", want, said)
			}
		}
		return " " + testOwnerKey + "\r", nil // as pasted
	}
	if err := Leave(t.Context(), env); err != nil {
		t.Fatalf("Leave: %v\n%s", err, out)
	}
	if got := g.asked(); len(got) != 1 || got[0] != "Bearer "+testOwnerKey+" ctt_test" {
		t.Errorf("the gateway was asked %q", got)
	}
	if exists(t, filepath.Dir(env.ConfigPath)) || unit != "" && exists(t, unit) {
		t.Errorf("local files or the service stayed:\n%s", out)
	}
	if s := out.String(); !strings.Contains(s, "sevslaptop has left "+g.srv.URL) || strings.Contains(s, testOwnerKey) ||
		strings.Contains(s, "ctt_test") || strings.Contains(s, "stays listed") {
		t.Errorf("output:\n%s", s)
	}
}

// TestLeaveKeepsTheFilesWhenAsked: any answer but yes keeps the files, and uninstall deletes them
// later. The service goes with the box, since its token no longer works.
func TestLeaveKeepsTheFilesWhenAsked(t *testing.T) {
	for _, answer := range []string{"n\n", "\n", ""} {
		g := newLeaveGateway(t, answerJSON(200, leftBody))
		env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\n"+answer)
		if err := Leave(t.Context(), env); err != nil {
			t.Fatalf("Leave: %v", err)
		}
		if !exists(t, env.ConfigPath) || !strings.Contains(out.String(), "ct-agent uninstall") {
			t.Errorf("%q: the files went, or leave does not name uninstall:\n%s", answer, out)
		}
		if unit != "" && exists(t, unit) {
			t.Errorf("%q: the service stayed, so the agent comes back at the next login", answer)
		}
		if err := Uninstall(t.Context(), env, true); err != nil || exists(t, filepath.Dir(env.ConfigPath)) {
			t.Errorf("%q: uninstall afterwards: %v", answer, err)
		}
	}
}

// TestLeaveFailuresKeepEverything: a cancelled, refused or failed leave changes nothing on this
// computer and says what to do. Only an answer that says this box left counts as success.
func TestLeaveFailuresKeepEverything(t *testing.T) {
	dropped := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	refusal := func(msg string) string { return `{"error":{"message":"` + msg + `"}}` }
	for _, tc := range []struct {
		name    string
		answer  http.HandlerFunc
		key     string
		typed   string
		asks    int
		err     string // "" for a leave the producer cancelled
		says    []string
		mayHave bool // the box may have left
	}{
		{"cancelled", nil, testOwnerKey, "no\n", 0, "", []string{"cancelled before it asked"}, false},
		{"end of input", nil, testOwnerKey, "", 0, "", []string{"cancelled"}, false},
		{"no key", nil, "", "sevslaptop\n", 0, "starts with ctk_",
			[]string{"If you have lost the owner key, ask the gateway's operator to release the name"}, false},
		{"a box token for the key", nil, "ctt_test", "sevslaptop\n", 0, "starts with ctk_", nil, false},
		{"refused", answerJSON(403, refusal("wrong secrets")), testOwnerKey, "sevslaptop\n", 1, "wrong secrets",
			[]string{"ct-agent uninstall", "operator"}, false},
		{"rate limited", answerJSON(429, refusal("rate limit exceeded")), testOwnerKey, "sevslaptop\n", 1, "rate limit exceeded",
			[]string{"in a minute"}, false},
		{"a gateway without the route", answerJSON(404, refusal("not found")), testOwnerKey, "sevslaptop\n", 1, "does not take ct-agent leave",
			[]string{"operator"}, false},
		{"a gateway error", answerJSON(500, refusal("internal error")), testOwnerKey, "sevslaptop\n", 1, "internal error", nil, true},
		{"a redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", http.StatusFound) },
			testOwnerKey, "sevslaptop\n", 1, "302", nil, true},
		{"a sign-in page", answerJSON(200, "<html>Welcome to the cafe"), testOwnerKey, "sevslaptop\n", 1, "200", nil, true},
		{"another box's answer", answerJSON(200, `{"box":"other","left":true}`), testOwnerKey, "sevslaptop\n", 1, "200", nil, true},
		{"the reply is lost", dropped, testOwnerKey, "sevslaptop\n", 1, "EOF", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newLeaveGateway(t, tc.answer)
			env, out, unit := leaveHome(t, g.srv.URL, tc.typed)
			env.ReadSecret = func(context.Context) (string, error) { return tc.key, nil }
			before, err := os.ReadFile(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			err = Leave(t.Context(), env)
			said := out.String()
			if err != nil {
				said += err.Error()
			}
			if (err != nil) != (tc.err != "") || !strings.Contains(said, tc.err) {
				t.Errorf("Leave: %v, want %q", err, tc.err)
			}
			for _, want := range tc.says {
				if !strings.Contains(said, want) {
					t.Errorf("leave does not say %q:\n%s", want, said)
				}
			}
			if got := strings.Contains(said, "may have left") && strings.Contains(said, "ct-agent leave again"); got != tc.mayHave {
				t.Errorf("leave says the box may have left, and to run it again: %v, want %v\n%s", got, tc.mayHave, said)
			}
			if len(g.asked()) != tc.asks {
				t.Errorf("the gateway was asked %d times, want %d", len(g.asked()), tc.asks)
			}
			if after, err := os.ReadFile(env.ConfigPath); err != nil || string(after) != string(before) {
				t.Errorf("config.json changed: %v", err)
			}
			if unit != "" && !exists(t, unit) {
				t.Error("the service went")
			}
			if strings.Contains(said, testOwnerKey) {
				t.Errorf("the owner key is in the output:\n%s", said)
			}
			if strings.Contains(said, "still on") || strings.Contains(said, "stays on") {
				t.Errorf("leave says the box is on the gateway, and an earlier leave may have taken it off:\n%s", said)
			}
		})
	}
}

// TestLeaveCannotReachTheGateway: with no gateway to answer, the request never went out. Leave says
// that alone, since an earlier leave whose answer was lost may have taken the box off.
func TestLeaveCannotReachTheGateway(t *testing.T) {
	g := newLeaveGateway(t, nil)
	g.srv.Close()
	env, _, _ := leaveHome(t, g.srv.URL, "sevslaptop\n")
	err := Leave(t.Context(), env)
	if err == nil || !strings.Contains(err.Error(), "could not reach") || !strings.Contains(err.Error(), "this request changed nothing there") ||
		strings.Contains(err.Error(), "still on") || !exists(t, env.ConfigPath) {
		t.Errorf("Leave: %v", err)
	}
}

// TestLeaveCannotStopTheAgent: leave stops the running agent before it asks the gateway. When it
// cannot, it says that it asked for nothing, and the files stay.
func TestLeaveCannotStopTheAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses a write to a locked file")
	}
	g := newLeaveGateway(t, answerJSON(200, leftBody))
	env, _, _ := leaveHome(t, g.srv.URL, "sevslaptop\n")
	release, _, err := lockRun(env.ConfigPath+".lock", "sevslaptop", g.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(env.ConfigPath+".lock", []byte("no process id\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = Leave(t.Context(), env)
	if err == nil || !strings.Contains(err.Error(), "leave ended before it asked "+g.srv.URL) || strings.Contains(err.Error(), "still on") ||
		len(g.asked()) != 0 || !exists(t, env.ConfigPath) {
		t.Errorf("Leave: %v; the gateway was asked %d times", err, len(g.asked()))
	}
}

// TestLeaveAgainAfterALostReply: the gateway removes the box and its answer is lost. The second
// leave gets already_left, and goes on to the files.
func TestLeaveAgainAfterALostReply(t *testing.T) {
	var mu sync.Mutex
	gone := false
	g := newLeaveGateway(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first := !gone
		gone = true
		mu.Unlock()
		if first {
			panic(http.ErrAbortHandler)
		}
		answerJSON(200, `{"box":"sevslaptop","left":true,"already_left":true}`)(w, r)
	})
	env, out, _ := leaveHome(t, g.srv.URL, "sevslaptop\n")
	if err := Leave(t.Context(), env); err == nil || !exists(t, env.ConfigPath) {
		t.Fatalf("the lost reply: %v", err)
	}
	env.In = strings.NewReader("sevslaptop\nyes\n")
	if err := Leave(t.Context(), env); err != nil {
		t.Fatalf("the second leave: %v", err)
	}
	if !strings.Contains(out.String(), "sevslaptop had already left") || exists(t, filepath.Dir(env.ConfigPath)) {
		t.Errorf("after the second leave:\n%s", out)
	}
}

// TestLeaveNeedsATerminalAndAToken: leave asks on a terminal alone, and needs the box token, which a
// supervisor may hold.
func TestLeaveNeedsATerminalAndAToken(t *testing.T) {
	g := newLeaveGateway(t, answerJSON(200, leftBody))
	env, out, _ := leaveHome(t, g.srv.URL, "sevslaptop\nn\n")
	quiet := env
	quiet.In = nil
	if err := Leave(t.Context(), quiet); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("with no terminal: %v", err)
	}
	if err := SaveConfig(env.ConfigPath, Config{Server: g.srv.URL, Box: "sevslaptop", TokenFromSupervisor: true}); err != nil {
		t.Fatal(err)
	}
	if err := Leave(t.Context(), env); err == nil || !strings.Contains(err.Error(), "--token-stdin") {
		t.Errorf("with the token at the supervisor: %v", err)
	}
	if len(g.asked()) != 0 {
		t.Fatalf("the gateway was asked %q", g.asked())
	}
	env.Token = "ctt_from_the_supervisor"
	if err := Leave(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if got := g.asked(); len(got) != 1 || !strings.HasSuffix(got[0], " ctt_from_the_supervisor") {
		t.Errorf("the gateway was asked %q", got)
	}
	if s := out.String(); strings.Contains(s, "ctt_from") || !strings.Contains(s, "program that runs ct-agent") {
		t.Errorf("output:\n%s", s)
	}
}

// TestLeaveSparesOtherBoxes: one computer can hold a box on each of several gateways, each with its
// own configuration. Leaving one, or uninstalling it, keeps the others' files and service.
func TestLeaveSparesOtherBoxes(t *testing.T) {
	for _, how := range []string{"leave", "uninstall", "leave with no service", "uninstall with no service"} {
		t.Run(how, func(t *testing.T) {
			g := newLeaveGateway(t, answerJSON(200, leftBody))
			env, out, unit := leaveHome(t, "https://communitytokens.org", "sevslaptop\ny\n")
			home := env.ConfigPath
			env.ConfigPath = filepath.Join(filepath.Dir(home), "frankfurt.json")
			saveTestConfig(t, env, g.srv.URL, "http://127.0.0.1:9", "qwen4:35b-a3b")
			if unit != "" && strings.HasSuffix(how, "no service") {
				if err := os.Remove(unit); err != nil {
					t.Fatal(err)
				}
				unit = ""
			}
			var err error
			if strings.HasPrefix(how, "leave") {
				err = Leave(t.Context(), env)
			} else {
				err = Uninstall(t.Context(), env, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if exists(t, env.ConfigPath) || !exists(t, home) {
				t.Errorf("frankfurt.json there: %v, config.json there: %v\n%s", exists(t, env.ConfigPath), exists(t, home), out)
			}
			if unit != "" && !exists(t, unit) {
				t.Error("the other box's service went")
			}
		})
	}
}

// TestLeaveSparesEnrollmentsInSubFolders: another box's configuration, or a ct-exec node's token or
// secrets, can sit in a folder under ~/.communitytokens. Leave and uninstall then name and delete
// this box's configuration alone.
func TestLeaveSparesEnrollmentsInSubFolders(t *testing.T) {
	const box = `{"server":"https://frankfurt.communitytokens.org","box":"second","token":"ctt_second"}`
	for _, other := range []struct{ file, body string }{
		{"frankfurt/config.json", box},
		{"gateways/frankfurt/box.json", box},
		{"exec/config.json", `{"server":"https://communitytokens.org","token":"placeholder","gateway_key":"","max_calls":0,"enabled":null}`},
		{"exec/secrets.json", `{"name":"placeholder"}`},
	} {
		for _, how := range []string{"leave", "uninstall"} {
			t.Run(how+" "+other.file, func(t *testing.T) {
				g := newLeaveGateway(t, answerJSON(200, leftBody))
				env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\ny\n")
				path := filepath.Join(filepath.Dir(env.ConfigPath), filepath.FromSlash(other.file))
				if err := privfile.Write(path, []byte(other.body)); err != nil {
					t.Fatal(err)
				}
				command := Leave
				if how == "uninstall" {
					env.In = strings.NewReader("y\n")
					command = func(ctx context.Context, env Env) error { return Uninstall(ctx, env, false) }
				}
				if err := command(t.Context(), env); err != nil {
					t.Fatal(err)
				}
				if exists(t, env.ConfigPath) || !exists(t, path) || !strings.Contains(out.String(), env.ConfigPath) {
					t.Errorf("config.json there: %v, %s there: %v\n%s", exists(t, env.ConfigPath), other.file, exists(t, path), out)
				}
				if unit != "" && exists(t, unit) {
					t.Error("this box's service stayed")
				}
			})
		}
	}
}

// TestLeaveWithARelativeConfig: --config takes a path from the folder the producer is in. Leave and
// uninstall match it to the service that names the same file in full, and take that service off.
func TestLeaveWithARelativeConfig(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("ct-agent service supports macOS and Linux")
	}
	for _, how := range []string{"leave y", "leave n", "uninstall"} {
		t.Run(how, func(t *testing.T) {
			g := newLeaveGateway(t, answerJSON(200, leftBody))
			env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\n"+strings.TrimPrefix(how, "leave ")+"\n")
			t.Chdir(filepath.Dir(env.ConfigPath))
			env.ConfigPath = "config.json"
			var err error
			if how == "uninstall" {
				err = Uninstall(t.Context(), env, true)
			} else {
				err = Leave(t.Context(), env)
			}
			if err != nil {
				t.Fatal(err)
			}
			if exists(t, unit) || !strings.Contains(out.String(), "Removed ") {
				t.Errorf("the service there: %v\n%s", exists(t, unit), out)
			}
		})
	}
}

// TestLeaveKnowsAnOlderUnitsSpelling: ct-agent before 0.1.29 wrote --config into the unit as it was
// typed. Leave and uninstall know this box's service by the file the unit names, however it is spelled.
func TestLeaveKnowsAnOlderUnitsSpelling(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("ct-agent service supports macOS and Linux")
	}
	for _, how := range []string{"leave", "uninstall"} {
		for _, spelled := range []string{".communitytokens/config.json", "./.communitytokens/config.json", "HOME//.communitytokens/config.json"} {
			t.Run(how+" "+spelled, func(t *testing.T) {
				g := newLeaveGateway(t, answerJSON(200, leftBody))
				env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\ny\n")
				dir := filepath.Dir(env.ConfigPath)
				t.Chdir(filepath.Dir(dir))
				env.ConfigPath = strings.Replace(spelled, "HOME", filepath.Dir(dir), 1)
				old, err := renderServiceUnit(runtime.GOOS, filepath.Join(dir, "bin", "ct-agent"), env.ConfigPath, filepath.Join(dir, "ct-agent.log"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(unit, []byte(old), 0o600); err != nil {
					t.Fatal(err)
				}
				if how == "leave" {
					err = Leave(t.Context(), env)
				} else {
					err = Uninstall(t.Context(), env, true)
				}
				if err != nil {
					t.Fatal(err)
				}
				if exists(t, unit) || exists(t, dir) {
					t.Errorf("the service there: %v, the folder there: %v\n%s", exists(t, unit), exists(t, dir), out)
				}
			})
		}
	}
}

// TestLeaveSparesAServiceThatRunsFromTheFolder: another box's configuration can sit elsewhere while its
// service runs the ct-agent in ~/.communitytokens. That program and the service stay.
func TestLeaveSparesAServiceThatRunsFromTheFolder(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("ct-agent service supports macOS and Linux")
	}
	for _, how := range []string{"leave", "uninstall"} {
		t.Run(how, func(t *testing.T) {
			g := newLeaveGateway(t, answerJSON(200, leftBody))
			env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\ny\n")
			exe := filepath.Join(filepath.Dir(env.ConfigPath), "bin", "ct-agent")
			if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(exe, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			other := env
			other.ConfigPath = filepath.Join(t.TempDir(), "frankfurt.json")
			saveTestConfig(t, other, "https://frankfurt.communitytokens.org", "http://127.0.0.1:9", "qwen4:35b-a3b")
			if err := ServiceInstall(Env{Out: &syncBuf{}, ConfigPath: other.ConfigPath}, exe); err != nil {
				t.Fatal(err)
			}
			var err error
			if how == "leave" {
				err = Leave(t.Context(), env)
			} else {
				err = Uninstall(t.Context(), env, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if exists(t, env.ConfigPath) || !exists(t, exe) || !exists(t, unit) || !exists(t, other.ConfigPath) {
				t.Errorf("config.json there: %v; the other box's program %v, service %v, configuration %v\n%s", exists(t, env.ConfigPath),
					exists(t, exe), exists(t, unit), exists(t, other.ConfigPath), out)
			}
		})
	}
}

// TestUninstallDeletesCopiesOfItsOwnEnrollment: a copy of this box's configuration holds its token and
// no other box, so the folder goes with it.
func TestUninstallDeletesCopiesOfItsOwnEnrollment(t *testing.T) {
	env, out, _ := leaveHome(t, "https://communitytokens.org", "")
	copied, err := LoadConfig(env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(env.ConfigPath+".bak", copied); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(t.Context(), env, true); err != nil || exists(t, filepath.Dir(env.ConfigPath)) {
		t.Errorf("uninstall with a copy beside it: %v\n%s", err, out)
	}
}

// TestLeaveKeepsANewEnrollment: an enrollment saved while leave waited for its answer belongs to a
// box that has not left, so its files and service stay.
func TestLeaveKeepsANewEnrollment(t *testing.T) {
	var path string
	g := newLeaveGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if err := SaveConfig(path, Config{Server: "http://" + r.Host, Box: "second-box", Token: "ctt_second"}); err != nil {
			t.Error(err)
		}
		answerJSON(200, leftBody)(w, r)
	})
	env, out, unit := leaveHome(t, g.srv.URL, "sevslaptop\ny\n")
	path = env.ConfigPath
	if err := Leave(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if cfg, err := LoadConfig(path); err != nil || cfg.Token != "ctt_second" || !strings.Contains(out.String(), "second-box") {
		t.Errorf("the new enrollment: %+v %v\n%s", cfg, err, out)
	}
	if unit != "" && !exists(t, unit) {
		t.Error("the new enrollment's service went")
	}
}

// TestUninstallNamesLeaveFirst: uninstall deletes the box token that leave needs, so it names leave
// before it asks. A producer whom leave sent there has a box that is off the network already, so what
// uninstall says of the network holds for both.
func TestUninstallNamesLeaveFirst(t *testing.T) {
	env, out, _ := leaveHome(t, "https://communitytokens.org", "n\n")
	if err := Uninstall(t.Context(), env, false); err != nil {
		t.Fatal(err)
	}
	before, _, asked := strings.Cut(out.String(), "[y/N]")
	if !asked || !strings.Contains(before, "Unless you ran ct-agent leave, the box stays on the network") ||
		!strings.Contains(before, "run ct-agent leave first") || !exists(t, env.ConfigPath) {
		t.Errorf("uninstall's words:\n%s", out)
	}
}
