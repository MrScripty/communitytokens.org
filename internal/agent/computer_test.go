//go:build darwin || linux || windows

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/hw"
)

// TestComputerID: the id is HMAC-SHA256 keyed by the machine id over a fixed text and the gateway's
// address, in the hex the gateway takes. One gateway gets one id however its address is written, two
// gateways get two, and so do two computers.
func TestComputerID(t *testing.T) {
	const gw = "https://communitytokens.org"
	mac := hmac.New(sha256.New, []byte(testMachineID))
	mac.Write([]byte("communitytokens computer id communitytokens.org"))
	want := hex.EncodeToString(mac.Sum(nil))
	for _, server := range []string{gw, "https://CommunityTokens.org", gw + ":443"} {
		if got := computerID(testMachineID, server); got != want {
			t.Errorf("%s: %q, want %q", server, got, want)
		}
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(want) || strings.Contains(want, testMachineID) {
		t.Errorf("the id %q", want)
	}
	seen := map[string]string{want: gw}
	for _, c := range [][2]string{{testMachineID, "https://frankfurt.example.org"}, {testMachineID, gw + ":8443"},
		{testMachineID, "http://127.0.0.1:8080"}, {testMachineID, "http://127.0.0.1:8081"}, {strings.Repeat("0f", 16), gw}} {
		got := computerID(c[0], c[1])
		if other, ok := seen[got]; ok || len(got) != 64 {
			t.Errorf("%v: %q is also the id of %s", c, got, other)
		}
		seen[got] = c[1]
	}
	if got := computerID("", gw); got != "" {
		t.Errorf("no machine id gives %q, want none", got)
	}
}

// TestMachineIDDefault: an agent whose environment names no reader reads this computer's own id.
func TestMachineIDDefault(t *testing.T) {
	env, err := Env{ConfigPath: filepath.Join(t.TempDir(), "config.json")}.withDefaults()
	if err != nil {
		t.Fatal(err)
	}
	got, gotErr := env.MachineID(t.Context())
	want, wantErr := hw.MachineID(t.Context())
	if got != want || (gotErr == nil) != (wantErr == nil) { // the ids stay out of the message
		t.Errorf("the default reader differs from hw.MachineID: errors %v and %v", gotErr, wantErr)
	}
}

// enrolledRun enrolls box on gw with a configuration of its own, as a second box on the computer
// has, starts run, and waits until the gateway shows it online. It returns run's output.
func enrolledRun(t *testing.T, gw *testGateway, engineURL, box string, machineID func(context.Context) (string, error)) *syncBuf {
	t.Helper()
	env, out := newTestEnv(t, engineURL)
	env.MachineID = machineID
	s := gw.start(t, box)
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatal(err)
	}
	startRun(t, env)
	waitFor(t, box+" online", func() bool { return boxStatus(t, gw, box) == "online" })
	saved, err := os.ReadFile(filepath.Clean(env.ConfigPath))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "computer") || strings.Contains(string(saved), testMachineID) {
		t.Errorf("the configuration holds the computer's id: %s", saved)
	}
	return out
}

// TestRunNamesItsComputer: two boxes on one computer send the gateway one id, by which it counts the
// hardware once, and the machine id itself goes nowhere: neither to the gateway, nor to the output.
// Enrollment sends no id, and a second gateway gets another. A computer whose machine id cannot be
// read serves as before, sends none and counts by itself.
func TestRunNamesItsComputer(t *testing.T) {
	eng, gw, away := newStubEngine(t), newTestGateway(t), newTestGateway(t)
	readable := func(context.Context) (string, error) { return testMachineID, nil }
	stored := func(gw *testGateway, box string) string {
		t.Helper()
		b, err := gw.st.GetBox(t.Context(), box)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.CardJSON, testMachineID) || strings.Contains(b.CardJSON, "omputer") {
			t.Errorf("%s: the card names the computer: %s", box, b.CardJSON)
		}
		return b.ComputerID
	}
	totalMemory := func() int {
		t.Helper()
		var s struct {
			Memory int `json:"memory_gb_total"`
		}
		_, b := gw.call(t, "GET", "/api/stats", nil)
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return s.Memory
	}
	outs := []*syncBuf{enrolledRun(t, gw, eng.srv.URL, "chat", readable), enrolledRun(t, gw, eng.srv.URL, "speech", readable),
		enrolledRun(t, away, eng.srv.URL, "chat", readable)}
	id := stored(gw, "chat")
	if id != computerID(testMachineID, gw.srv.URL) || id == "" || stored(gw, "speech") != id {
		t.Errorf("one computer's boxes sent %q and %q, want both %q", id, stored(gw, "speech"), computerID(testMachineID, gw.srv.URL))
	}
	if other := stored(away, "chat"); other == "" || other == id {
		t.Errorf("a second gateway got %q, and the first %q", other, id)
	}
	waitFor(t, "the computer to count once", func() bool { return totalMemory() == testHardware.MemoryGB })

	out := enrolledRun(t, gw, eng.srv.URL, "unknown", func(context.Context) (string, error) { return "", errors.New("the file is empty") })
	if got := stored(gw, "unknown"); got != "" {
		t.Errorf("a computer with no readable machine id sent %q", got)
	}
	waitFor(t, "the box without an id to count by itself", func() bool { return totalMemory() == 2*testHardware.MemoryGB })
	if !strings.Contains(out.String(), "the file is empty") {
		t.Errorf("run does not say why the box counts by itself: %s", out)
	}
	for _, o := range outs {
		if s := o.String(); strings.Contains(s, testMachineID) || strings.Contains(s, id) {
			t.Errorf("the output holds the computer's id: %s", s)
		}
	}
	gw.mu.Lock()
	defer gw.mu.Unlock()
	for _, m := range gw.redeems {
		if b, _ := json.Marshal(m); strings.Contains(string(b), "omputer") || strings.Contains(string(b), testMachineID) {
			t.Errorf("enrollment names the computer: %s", b)
		}
	}
}
