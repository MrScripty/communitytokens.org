package recommend

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRefreshFromArtificialAnalysis(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/language/models/free":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"aa-101","name":"Meta Muse Glimmer 1.5 30B","slug":"muse-glimmer-1.5-30b","open_weights":true,"model_creator":{"name":"Meta"},"evaluations":{"artificial_analysis_intelligence_index":86.4}},
				{"id":"aa-102","name":"Proprietary Frontier X","slug":"prop-x","open_weights":false,"model_creator":{"name":"ClosedCo"},"evaluations":{"artificial_analysis_intelligence_index":99.0}},
				{"id":"aa-103","name":"New Open Frontier 50B","slug":"new-open-frontier-50b","open_weights":true,"model_creator":{"name":"OpenLab"},"evaluations":{"artificial_analysis_intelligence_index":91.2}}
			]}`))
		case "/media/text-to-image/models/free":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"aa-201","name":"FLUX.1 [schnell]","slug":"flux-1-schnell","open_weights":true,"creator":"Black Forest Labs","elo":1265.5}
			]}`))
		default:
			http.Error(w, "pro tier only", http.StatusForbidden)
		}
	}))
	t.Cleanup(srv.Close)

	base, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}

	res, err := RefreshFromArtificialAnalysis(t.Context(), base, RefreshOptions{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Now:     func() time.Time { return time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Catalog.FetchedAt != "2026-12-23" {
		t.Fatalf("FetchedAt = %q, want 2026-12-23", res.Catalog.FetchedAt)
	}
	if res.UpdatedCount < 2 {
		t.Fatalf("UpdatedCount = %d, want >= 2 (%v)", res.UpdatedCount, res.UpdatedModels)
	}

	// Verify Muse Glimmer received its exact AA ID and verified score.
	var glimmer *ModelEntry
	for i := range res.Catalog.Models {
		if res.Catalog.Models[i].ID == "aa-muse-glimmer-15-30b" {
			glimmer = &res.Catalog.Models[i]
		}
	}
	if glimmer == nil || glimmer.AAID != "aa-101" || glimmer.Score == nil || *glimmer.Score != 86.4 {
		t.Fatalf("glimmer not updated from AA API: %+v", glimmer)
	}

	// Verify proprietary model was ignored and new open-weights leader was surfaced in UnmappedLeaders.
	if len(res.UnmappedLeaders) != 1 || res.UnmappedLeaders[0].Name != "New Open Frontier 50B" {
		t.Fatalf("UnmappedLeaders = %+v, want [New Open Frontier 50B]", res.UnmappedLeaders)
	}

	md := FormatRefreshMarkdown(res)
	if !strings.Contains(md, "New Open Frontier 50B") || !strings.Contains(md, "86.40") {
		t.Fatalf("markdown missing expected details:\n%s", md)
	}
}

// TestRefreshKeepsScoresOfOtherLicencesOut checks that a refresh leaves an entry alone when the
// scoreboard holds a relative of its model under another licence, or another version of it.
func TestRefreshKeepsScoresOfOtherLicencesOut(t *testing.T) {
	base, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	merged, updated, unmapped := MergeArtificialAnalysis(base, []AAModel{
		{ID: "1", Name: "FLUX.1 [dev]", Slug: "flux-1-dev", Modality: "images", Score: 1300},
		{ID: "2", Name: "FLUX 3.1 [klein]", Slug: "flux-3-1-klein", Modality: "images", Score: 1290},
		{ID: "3", Name: "Fish Audio S1 mini", Slug: "fish-audio-s1-mini", Modality: "speech", Score: 1200},
		{ID: "4", Name: "Muse Glimmer 30B", Slug: "muse-glimmer-30b", Modality: "language", Score: 6},
	}, "2026-12-23")
	if len(updated) != 0 || len(unmapped) != 4 {
		t.Fatalf("updated = %v, unmapped = %+v, want no entry updated", updated, unmapped)
	}
	for i, m := range merged.Models {
		if m.QualityTier != base.Models[i].QualityTier {
			t.Errorf("%s took tier %d from another model", m.ID, m.QualityTier)
		}
	}

	_, updated, _ = MergeArtificialAnalysis(base, []AAModel{
		{ID: "5", Name: "FLUX.1 [schnell]", Slug: "flux-1-schnell", Modality: "images", Score: 1100},
		{ID: "6", Name: "Fish Audio S2 Pro", Slug: "fish-audio-s2-pro", Modality: "speech", Score: 1150},
		{ID: "7", Name: "Muse Glimmer 1.5 (xhigh)", Slug: "muse-glimmer-1-5", Modality: "language", Score: 34},
	}, "2026-12-23")
	if len(updated) != 3 {
		t.Fatalf("updated = %v, want the three catalog models matched", updated)
	}
}

func TestRefreshRejectsMissingKeyAndInsecureURL(t *testing.T) {
	base, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshFromArtificialAnalysis(t.Context(), base, RefreshOptions{}); err == nil {
		t.Fatal("accepted missing API key")
	}
	if _, err := RefreshFromArtificialAnalysis(t.Context(), base, RefreshOptions{
		BaseURL: "http://example.com/api/v2",
		APIKey:  "k",
	}); err == nil {
		t.Fatal("accepted non-https remote base URL")
	}
}
