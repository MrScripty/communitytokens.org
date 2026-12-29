package integration

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestOwnerInviteWithTheAgent: an owner whose box answers calls makes an invite, and a friend enrolls a
// second computer with it and ct-agent as it ships. The first call to the new box frees the invite's
// place and gives the owner Friend Bringer, and the steward reads who invited whom.
func TestOwnerInviteWithTheAgent(t *testing.T) {
	const model = "qwen4:35b-a3b"
	s := startSite(t, time.Now, time.After)
	computer := func(host string) (agent.Env, *lockedBuffer) {
		eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
			"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
			"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
		})
		t.Cleanup(eng.Close)
		out := &lockedBuffer{}
		return agent.Env{
			ConfigPath: filepath.Join(t.TempDir(), "config.json"),
			Out:        out,
			EngineURL:  eng.URL,
			Hardware: func(context.Context) (proto.Hardware, error) {
				return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7.4", Arch: "arm64"}, nil
			},
			Hostname:  func() string { return host },
			PollEvery: 100 * time.Millisecond,
		}, out
	}
	consumer := s.issueKey(t)
	call := func(box string) {
		t.Helper()
		waitFor(t, box+" online", 10*time.Second, func() bool { return s.hub.Online(box) })
		streamChat(t, s, box, consumer, map[string]any{"model": model, "stream": true,
			"messages": []map[string]string{{"role": "user", "content": "Say hello."}}})
		s.ledgerRow(t, box)
	}
	type list struct {
		CanMake   int `json:"can_make"`
		InvitedBy *struct {
			Box string `json:"box"`
		} `json:"invited_by"`
		Brought []struct {
			Box         string     `json:"box"`
			FirstCallAt *time.Time `json:"first_call_at"`
			HoldsPlace  bool       `json:"holds_place"`
		} `json:"brought"`
	}
	read := func(box, key string) list {
		t.Helper()
		var l list
		s.api(t, http.MethodGet, "/api/boxes/"+box+"/invites", nil, map[string]string{"Authorization": "Bearer " + key}, &l)
		return l
	}

	env, out := computer("kk-mbp")
	kk := enroll(t, s, s.url, "kk-box", model, env, out)
	runAgent(t, env)
	call("kk-box")

	var made struct {
		Code string `json:"code"`
		Link string `json:"link"`
	}
	s.api(t, http.MethodPost, "/api/boxes/kk-box/invites", struct{}{}, map[string]string{"Authorization": "Bearer " + kk}, &made)
	link, err := url.Parse(made.Link)
	if err != nil {
		t.Fatal(err)
	}
	// What a page reads from the link: the code stands after the #, which no browser sends.
	code, _ := strings.CutPrefix(link.Fragment, "invite=")
	if code == "" || code != made.Code || link.Query().Get("ref") != "kk-box" || strings.Contains(link.RequestURI(), code) {
		t.Fatal("the link holds its code somewhere else than after the #")
	}

	env, out = computer("pal-pc")
	pal := enrollWith(t, s, s.url, "pal-box", model, env, out, code)
	if l := read("pal-box", pal); l.InvitedBy == nil || l.InvitedBy.Box != "kk-box" {
		t.Errorf("the new owner reads %+v", l)
	}
	if l := read("kk-box", kk); l.CanMake != 2 || len(l.Brought) != 1 || l.Brought[0].Box != "pal-box" || !l.Brought[0].HoldsPlace {
		t.Fatalf("before the first call: %+v", l)
	}
	runAgent(t, env)
	call("pal-box")
	if l := read("kk-box", kk); l.CanMake != 3 || l.Brought[0].FirstCallAt == nil || l.Brought[0].HoldsPlace {
		t.Errorf("after the first call: %+v", l)
	}
	waitFor(t, "Friend Bringer", 10*time.Second, func() bool { // given once the relay ends
		as, err := s.st.Awards(t.Context(), "kk-box")
		if err != nil {
			t.Fatal(err)
		}
		held := make([]string, 0, len(as))
		for _, a := range as {
			held = append(held, a.Badge)
		}
		return slices.Contains(held, "friend-bringer")
	})
	var tree bytes.Buffer
	if err := gateway.Admin(t.Context(), s.st, []string{"invite-tree"}, &tree); err != nil {
		t.Fatal(err)
	}
	if got := tree.String(); !strings.HasPrefix(got, "kk-box  joined ") || !strings.Contains(got, "\n  pal-box  joined ") {
		t.Errorf("invite-tree\n%s", got)
	}
}
