package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateBoxProfileSelfServiceAndAdmin(t *testing.T) {
	t.Parallel()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	kk := e.enroll("kk-macbook", testCard("kk-host"), "Old Name")
	sev := e.enroll("sev", testCard("sev-host"), "Sev Laptop")
	e.addKey("key_consumer", "ctk_consumer", "", false)

	patch := func(box, bearer, body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/boxes/"+box, strings.NewReader(body))
		r.Host = "communitytokens.org"
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return e.serve(r)
	}

	// Unauthenticated, consumer key, and wrong box's owner key are rejected.
	patch("kk-macbook", "", `{"display_name":"M4 Max MacBook Pro"}`).wantError(t, http.StatusUnauthorized, "invalid key")
	patch("kk-macbook", "ctk_consumer", `{"display_name":"M4 Max MacBook Pro"}`).wantError(t, http.StatusForbidden, "owner key")
	patch("kk-macbook", sev.ownerKey, `{"display_name":"M4 Max MacBook Pro"}`).wantError(t, http.StatusForbidden, "only edit sev")

	// Empty update payload is rejected.
	patch("kk-macbook", kk.ownerKey, `{}`).wantError(t, http.StatusBadRequest, "provide at least one")

	// Owner updates display name and city cleanly without re-enrolling or changing token/badges.
	var card cardView
	patch("kk-macbook", kk.ownerKey, `{"display_name":"M4 Max MacBook Pro","location":"Vancouver","description":"Creative media rig"}`).
		want(t, http.StatusOK).decode(t, &card)
	if card.DisplayName != "M4 Max MacBook Pro" || card.Location != "Vancouver" || card.Description != "Creative media rig" {
		t.Fatalf("updated card = %+v", card)
	}

	// Partial update preserves untouched fields.
	card = cardView{}
	patch("kk-macbook", kk.ownerKey, `{"location":"Vancouver, BC"}`).want(t, http.StatusOK).decode(t, &card)
	if card.DisplayName != "M4 Max MacBook Pro" || card.Location != "Vancouver, BC" || card.Description != "Creative media rig" {
		t.Fatalf("partial updated card = %+v", card)
	}

	// The last step of joining sends an owner's sentence alone (ADR 0100): the name and the place stay.
	card = cardView{}
	patch("kk-macbook", kk.ownerKey, `{"description":"For my street."}`).want(t, http.StatusOK).decode(t, &card)
	if card.DisplayName != "M4 Max MacBook Pro" || card.Location != "Vancouver, BC" || card.Description != "For my street." {
		t.Fatalf("card with a new sentence = %+v", card)
	}

	// Admin CLI updates profile cleanly too.
	var out bytes.Buffer
	if err := Admin(t.Context(), e.st, []string{"profile", "sev", "--name", "Sev M4 Pro", "--location", "Vancouver"}, &out); err != nil {
		t.Fatalf("admin profile: %v", err)
	}
	if !strings.Contains(out.String(), `display_name="Sev M4 Pro"`) || !strings.Contains(out.String(), `location="Vancouver"`) {
		t.Fatalf("admin output = %q", out.String())
	}
	b, err := e.st.GetBox(t.Context(), "sev")
	if err != nil || b.DisplayName != "Sev M4 Pro" || b.Location != "Vancouver" {
		t.Fatalf("stored sev box = %+v, err=%v", b, err)
	}
}
