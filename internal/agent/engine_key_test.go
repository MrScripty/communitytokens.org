package agent

import (
	"context"
	"os"
	"strings"
	"testing"
)

const testEngineKey = "test-engine-key"

// authList returns the Authorization header of every request the stub engine has seen.
func (e *stubEngine) authList() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.auths...)
}

// checkEveryEngineCall fails unless the engine saw at least one request and every one carried
// want as its Authorization header.
func checkEveryEngineCall(t *testing.T, eng *stubEngine, want string) {
	t.Helper()
	auths, hits := eng.authList(), eng.hitList()
	if len(auths) == 0 {
		t.Fatal("the engine saw no request")
	}
	for i, a := range auths {
		if a != want {
			t.Errorf("%s carried Authorization %q, want %q", hits[i], a, want)
		}
	}
}

// checkKeyNotWritten fails if the engine key is in the output or in the configuration file.
func checkKeyNotWritten(t *testing.T, env Env, out *syncBuf) {
	t.Helper()
	if strings.Contains(out.String(), testEngineKey) {
		t.Errorf("the engine key is in the output:\n%s", out)
	}
	b, err := os.ReadFile(env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), testEngineKey) {
		t.Errorf("the engine key is in the configuration file: %s", b)
	}
}

// TestEngineKeyOnEveryRunRequest: run sends the engine key as a bearer token on detection's calls
// and on every relayed call, and never to the gateway (ADR 0024).
func TestEngineKeyOnEveryRunRequest(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.EngineKey = testEngineKey
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
	stop := startRun(t, env)
	c := gw.next(t)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat: %+v %q", a.head, a.body())
	}
	if a := c.do(2, "GET", "/v1/models", ""); a.head.Status != 200 {
		t.Fatalf("models: %+v %q", a.head, a.body())
	}
	if err := stop(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if eng.count("POST /v1/chat/completions") != 1 {
		t.Fatalf("engine hits %q", eng.hitList())
	}
	checkEveryEngineCall(t, eng, "Bearer "+testEngineKey)
	if a := <-gw.auth; strings.Contains(a, testEngineKey) {
		t.Errorf("the gateway was sent the engine key: %q", a)
	}
	checkKeyNotWritten(t, env, out)
}

// TestNoEngineKeyNoHeader: without a key the engine sees no Authorization header at all.
func TestNoEngineKeyNoHeader(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, _ := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen2.5:0.5b")
	startRun(t, env)
	c := gw.next(t)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen2.5:0.5b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat: %+v %q", a.head, a.body())
	}
	checkEveryEngineCall(t, eng, "")
}

// TestEngineKeyOnEnroll: enroll's detection and its model reads carry the key; the gateway's
// enrollment calls do not, and the key is not saved.
func TestEngineKeyOnEnroll(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	env.EngineKey = testEngineKey
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen2.5:0.5b")
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	checkEveryEngineCall(t, eng, "Bearer "+testEngineKey)
	if r := gw.lastRedeem(t); strings.Contains(string(r["card"]), testEngineKey) {
		t.Errorf("the redeem carried the engine key")
	}
	checkKeyNotWritten(t, env, out)
}

// TestEngineKeyNeedsEngineURL: a key goes only to the engine the producer named, so enroll and
// configure refuse one without --engine instead of offering it to every port detection scans.
func TestEngineKeyNeedsEngineURL(t *testing.T) {
	env, _ := newTestEnv(t, "")
	env.EngineKey = testEngineKey
	err := Enroll(context.Background(), env, "ABCD-EFGH", "https://communitytokens.org", "")
	if err == nil || !strings.Contains(err.Error(), "--engine") {
		t.Fatalf("enroll with a key and no engine: %v", err)
	}
	saveTestConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:8080", "qwen2.5:0.5b")
	err = Configure(context.Background(), env, "")
	if err == nil || !strings.Contains(err.Error(), "--engine") {
		t.Fatalf("configure with a key and no engine: %v", err)
	}
}
