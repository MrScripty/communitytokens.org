package integration

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// losesReplies carries each request to the gateway and loses the answer, as a connection that drops
// at the wrong moment does.
type losesReplies struct{}

func (losesReplies) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	return nil, errors.New("connection reset")
}

// TestLeaveWithTheAgent: a producer enrolls, serves a call, and leaves with ct-agent as it ships. The
// gateway removes the box, but its first answer is lost: leave keeps the files and says to run it
// again. The second leave hears that the box has left and deletes them. The call's ledger row stays.
func TestLeaveWithTheAgent(t *testing.T) {
	const box, model = "studio", "qwen4:35b-a3b"
	s := startSite(t, time.Now, time.After)
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	t.Cleanup(eng.Close)
	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return "studio-mbp" },
		PollEvery: 100 * time.Millisecond,
	}
	ownerKey := enroll(t, s, s.url, box, model, env, out)
	stopAgent := runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })
	streamChat(t, s, box, s.issueKey(t), map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": "Say hello."}}})
	s.ledgerRow(t, box)
	if err := stopAgent(); err != nil { // leave signals a run by its process id, which is this test's
		t.Fatal(err)
	}

	env.ReadSecret = func(context.Context) (string, error) { return ownerKey, nil }
	env.In = strings.NewReader(box + "\n")
	env.HTTP = &http.Client{Transport: losesReplies{}}
	if err := agent.Leave(t.Context(), env); err == nil || !strings.Contains(err.Error(), "may have left") {
		t.Fatalf("the leave whose reply was lost: %v", err)
	}
	if _, err := os.Stat(env.ConfigPath); err != nil {
		t.Fatal(err)
	}
	var cards []cardView
	s.api(t, http.MethodGet, "/api/boxes", nil, nil, &cards)
	if len(cards) != 0 {
		t.Fatalf("the gateway still lists %+v", cards)
	}

	env.In = strings.NewReader(box + "\ny\n")
	env.HTTP = nil
	if err := agent.Leave(t.Context(), env); err != nil {
		t.Fatalf("the second leave: %v\n%s", err, out)
	}
	if _, err := os.Stat(env.ConfigPath); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(out.String(), box+" had already left "+s.url) {
		t.Errorf("after the second leave, config.json: %v\n%s", err, out)
	}
	if row := s.ledgerRow(t, box); row.Status != http.StatusOK || row.Model != model {
		t.Errorf("the ledger row after leaving: %+v", row)
	}
}
