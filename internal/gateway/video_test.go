package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

func TestVideoRelaySyncAsyncAndMetering(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	const box = "test-video"
	e.addBox(box, "tok")
	e.addKey("k1", "ctk_one", "", false)
	e.proxy.PerMinute = 2 // tight limit to prove async GET polls don't exhaust generation quota
	e.proxy.PerDay = 100
	a := e.connect(box, "tok", true, proto.Model{Name: "wan2.1-t2v-1.3b"})

	doReq := func(method, path string, reqBody []byte, respCT string, respBody []byte) (int, http.Header, []byte) {
		t.Helper()
		type out struct {
			status int
			h      http.Header
			body   []byte
		}
		ch := make(chan out, 1)
		go func() {
			var rdr io.Reader
			if len(reqBody) > 0 {
				rdr = bytes.NewReader(reqBody)
			}
			req, _ := http.NewRequestWithContext(t.Context(), method, e.srv.URL+path, rdr)
			req.Header.Set("X-CT-Box", box)
			req.Header.Set("Authorization", "Bearer ctk_one")
			if len(reqBody) > 0 {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := e.srv.Client().Do(req)
			if err != nil {
				t.Errorf("%s %s: %v", method, path, err)
				ch <- out{}
				return
			}
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			ch <- out{status: resp.StatusCode, h: resp.Header.Clone(), body: b}
		}()
		f := a.nextReq()
		if f.Method != method || f.Path != path {
			t.Errorf("agent got %s %s, want %s %s", f.Method, f.Path, method, path)
		}
		head := proto.Frame{T: "head", ID: f.ID, Status: http.StatusOK}
		if respCT != "" {
			head.Header = map[string]string{"Content-Type": respCT}
		}
		a.send(head, proto.Frame{T: "body", ID: f.ID, Body: respBody}, proto.Frame{T: "end", ID: f.ID})
		select {
		case res := <-ch:
			return res.status, res.h, res.body
		case <-time.After(5 * time.Second):
			t.Fatalf("timeout waiting for %s %s", method, path)
			return 0, nil, nil
		}
	}

	mp4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00}

	// 1. Synchronous POST /v1/videos returning video/mp4 (FastAPI/Diffusers mode).
	status, hdr, body := doReq(http.MethodPost, "/v1/videos",
		[]byte(`{"model":"wan2.1-t2v-1.3b","prompt":"rain over Vancouver","seed":7}`),
		"video/mp4", mp4)
	if status != http.StatusOK || hdr.Get("Content-Type") != "video/mp4" || !bytes.Equal(body, mp4) {
		t.Fatalf("sync video: status=%d ct=%q len=%d", status, hdr.Get("Content-Type"), len(body))
	}

	// 2. Async POST /v1/videos -> multiple GET /v1/videos/{id} polls -> GET /v1/videos/{id}/content.
	status, _, _ = doReq(http.MethodPost, "/v1/videos",
		[]byte(`{"model":"wan2.1-t2v-1.3b","prompt":"comfy clip"}`),
		"application/json", []byte(`{"id":"job_42","status":"queued"}`))
	if status != http.StatusOK {
		t.Fatalf("async create status = %d", status)
	}
	// Three polls exceed PerMinute=2 if polls counted toward generation rate limits.
	for i := 0; i < 3; i++ {
		status, hdr, _ = doReq(http.MethodGet, "/v1/videos/job_42", nil,
			"application/json", []byte(`{"id":"job_42","status":"in_progress","progress":50}`))
		if status != http.StatusOK || hdr.Get("Content-Type") != "application/json" {
			t.Fatalf("poll %d: status=%d ct=%q", i, status, hdr.Get("Content-Type"))
		}
	}
	status, hdr, body = doReq(http.MethodGet, "/v1/videos/job_42/content", nil, "video/mp4", mp4)
	if status != http.StatusOK || hdr.Get("Content-Type") != "video/mp4" || !bytes.Equal(body, mp4) {
		t.Fatalf("content download: status=%d ct=%q len=%d", status, hdr.Get("Content-Type"), len(body))
	}

	// 3. Unsafe HTML content type on /v1/videos/{id}/content is forced to application/json.
	status, hdr, _ = doReq(http.MethodGet, "/v1/videos/job_42/content", nil, "text/html", []byte("<html>nope</html>"))
	if status != http.StatusOK || hdr.Get("Content-Type") != "application/json" {
		t.Fatalf("unsafe html on content: status=%d ct=%q", status, hdr.Get("Content-Type"))
	}

	// 4. Ledger recorded: 1 sync video (media_kind=video, eq=nil), 1 async create (no media_kind),
	// 1 async content download (media_kind=video, eq=nil), 1 html-downgraded content (no media_kind),
	// and ZERO intermediate poll rows.
	rows, err := e.st.LedgerRows(t.Context(), 20, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("ledger row count = %d, want 4 (no poll spam)", len(rows))
	}
	videoRows := 0
	for _, r := range rows {
		if r.MediaKind == store.MediaKindVideo {
			videoRows++
			if r.MediaUnit != store.MediaUnitVideo || r.MediaQty == nil || *r.MediaQty != 1 {
				t.Errorf("video row media = (%q, %q, %v), want (video, video, 1)", r.MediaKind, r.MediaUnit, r.MediaQty)
			}
			if r.EquivalentTokens == nil || *r.EquivalentTokens != store.EqTokensPerVideo {
				t.Errorf("video row equivalent_tokens = %v, want %d", r.EquivalentTokens, store.EqTokensPerVideo)
			}
		}
	}
	if videoRows != 2 {
		t.Errorf("video media rows = %d, want 2 (sync mp4 + async content mp4)", videoRows)
	}

	// Verify store.BoxTotal and /api/ledger aggregate videos_generated + equivalent_tokens.
	wantEq := int64(2 * store.EqTokensPerVideo)
	bt, err := e.st.BoxTotal(t.Context(), box)
	if err != nil {
		t.Fatal(err)
	}
	if bt.Videos != 2 || bt.EquivalentTokens != wantEq {
		t.Errorf("BoxTotal videos=%d eq=%d, want 2 and %d", bt.Videos, bt.EquivalentTokens, wantEq)
	}
	gw := NewGateway(e.hub, e.proxy)
	rec := httptest.NewRecorder()
	ledReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/ledger?limit=10&include_test=1", nil)
	ledReq.Host = "communitytokens.org"
	gw.ServeHTTP(rec, ledReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/ledger status = %d", rec.Code)
	}
	var ledResp struct {
		EquivalentFormula store.EquivalentFormula `json:"equivalent_formula"`
		Totals            struct {
			All totalsView `json:"all"`
		} `json:"totals"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&ledResp); err != nil {
		t.Fatal(err)
	}
	if ledResp.EquivalentFormula.VideoTokens != store.EqTokensPerVideo {
		t.Errorf("equivalent_formula.video_tokens = %d, want %d", ledResp.EquivalentFormula.VideoTokens, store.EqTokensPerVideo)
	}
	if ledResp.Totals.All.Videos != 2 || ledResp.Totals.All.EquivalentTokens != wantEq {
		t.Errorf("/api/ledger totals.all videos=%d eq=%d, want 2 and %d", ledResp.Totals.All.Videos, ledResp.Totals.All.EquivalentTokens, wantEq)
	}

	// 5. Invalid video job paths answer 404 before reaching the agent.
	for _, bad := range []string{"/v1/videos/", "/v1/videos/..%2Fhealth", "/v1/videos/a/b"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+bad, nil)
		req.Header.Set("X-CT-Box", box)
		req.Header.Set("Authorization", "Bearer ctk_one")
		resp, err := e.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", bad, resp.StatusCode)
		}
	}
}

func TestMCPListVideoBoxes(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("krugpalace")
	card.Capabilities = []string{proto.CapVideos}
	card.Models = []proto.Model{{Name: "wan2.1-t2v-1.3b"}}
	kp := e.enroll("krugpalace", card, "Krugpalace")
	e.connectCard("krugpalace", kp.token, true, &card)

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ct_list_boxes","arguments":{"status":"online","capability":"videos"}}}`))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	res := e.serve(r).want(t, http.StatusOK)
	if !strings.Contains(string(res.body), `"krugpalace"`) || !strings.Contains(string(res.body), `"wan2.1-t2v-1.3b"`) {
		t.Fatalf("MCP ct_list_boxes videos = %s", res.body)
	}
}

func TestVideoStatsAggregate(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("krugpalace")
	card.Capabilities = []string{proto.CapVideos}
	e.enroll("krugpalace", card, "Krugpalace")

	vidQty := 1.0
	if err := e.st.InsertUsage(t.Context(), store.Usage{
		ID: "u-vid-1", TS: fc.Now(), Box: "krugpalace", KeyID: "k1", Model: "wan2.1-t2v-1.3b",
		DurationMS: 90000, Status: 200,
		MediaKind: store.MediaKindVideo, MediaUnit: store.MediaUnitVideo, MediaQty: &vidQty,
		EquivalentTokens: store.EquivalentTokensFor(store.MediaUnitVideo, vidQty),
	}); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/stats", nil)
	r.Host = "communitytokens.org"
	var st statsView
	e.serve(r).want(t, http.StatusOK).decode(t, &st)
	if st.VideosCreatedAll != 1 || st.EquivalentTokensAll != store.EqTokensPerVideo {
		t.Fatalf("/api/stats videos=%d eq=%d, want 1 and %d", st.VideosCreatedAll, st.EquivalentTokensAll, store.EqTokensPerVideo)
	}
}
