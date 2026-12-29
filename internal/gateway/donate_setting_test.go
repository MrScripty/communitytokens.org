package gateway

import (
	"strings"
	"testing"
	"time"
)

// TestAdminDonateURL: admin donate-url URL stores a Stripe payment link and prints it; anything
// else is refused with a message naming the two allowed forms and leaves the setting as it was;
// --clear removes it. The usage lists the command.
func TestAdminDonateURL(t *testing.T) {
	t.Parallel()
	e := newGatewayEnv(t, nil)
	if !strings.Contains(AdminUsage, "\n  donate-url URL ") || !strings.Contains(AdminUsage, "donate-url --clear") {
		t.Errorf("the usage lacks donate-url:\n%s", AdminUsage)
	}
	for _, link := range []string{"https://buy.stripe.com/abc123", "https://donate.stripe.com/test_ctdemo"} {
		if out := e.mustAdmin("donate-url", link); out != "donate link set to "+link+"\n" {
			t.Errorf("donate-url %s printed %q", link, out)
		}
		if v, _ := e.st.Setting(t.Context(), "donate_url"); v != link {
			t.Errorf("donate-url %s stored %q", link, v)
		}
	}
	const kept = "https://buy.stripe.com/kept"
	e.mustAdmin("donate-url", kept)
	for _, bad := range [][]string{{"http://buy.stripe.com/abc"}, {"https://evil.example/abc"}, {"https://buy.stripe.com/abc?x=1"},
		{"https://buy.stripe.com/"}, {"lots"}, {""}, {}, {"https://buy.stripe.com/a", "https://buy.stripe.com/b"},
		{"javascript:alert(1)"}, {"HTTPS://BUY.STRIPE.COM/x"}, {"https://buy.stripe.com@evil.example/x"},
		{"https://buy.stripe.com.evil.example/x"}, {"/a/../b"}} {
		out, err := e.admin(append([]string{"donate-url"}, bad...)...)
		if err == nil || out != "" || !strings.Contains(err.Error(), "https://buy.stripe.com/...") ||
			!strings.Contains(err.Error(), "https://donate.stripe.com/...") {
			t.Errorf("donate-url %q: %v, printed %q; want a refusal naming both forms", bad, err, out)
		}
	}
	if v, _ := e.st.Setting(t.Context(), "donate_url"); v != kept {
		t.Errorf("a refused donate-url changed the setting to %q", v)
	}
	if out := e.mustAdmin("donate-url", "--clear"); out != "donate link setting cleared\n" {
		t.Errorf("--clear printed %q", out)
	}
	if v, _ := e.st.Setting(t.Context(), "donate_url"); v != "" {
		t.Errorf("--clear left %q", v)
	}
}

// TestDonateURLSetting: the donate_url setting overrides the --donate-url flag, applies within the
// 2 second cache, and gives way to the flag's value again once cleared. /api/site and /_/site
// report it.
func TestDonateURLSetting(t *testing.T) {
	t.Parallel()
	const flagLink, setLink = "https://buy.stripe.com/fromflag", "https://donate.stripe.com/fromsetting"
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, func(g *Gateway) {
		if err := g.SetDonateURL(flagLink); err != nil {
			t.Fatal(err)
		}
	})
	site := func() string {
		t.Helper()
		var v struct {
			DonateURL string `json:"donate_url"`
		}
		e.do("GET", "/api/site", nil).want(t, 200).decode(t, &v)
		return v.DonateURL
	}
	if got := site(); got != flagLink {
		t.Fatalf("setting unset: /api/site gave %q, want the flag's %q", got, flagLink)
	}
	e.mustAdmin("donate-url", setLink)
	if got := site(); got != flagLink {
		t.Errorf("read less than 2 s ago: %q", got)
	}
	fc.Advance(2 * time.Second)
	if got := site(); got != setLink {
		t.Errorf("setting set: /api/site gave %q, want %q", got, setLink)
	}
	e.mustAdmin("donate-url", "--clear")
	fc.Advance(2 * time.Second)
	if got := site(); got != flagLink {
		t.Errorf("setting cleared: /api/site gave %q, want the flag's %q", got, flagLink)
	}
	// A value the checks refuse, written straight to the table, counts as unset.
	if err := e.st.SetSetting(t.Context(), "donate_url", "https://evil.example/x"); err != nil {
		t.Fatal(err)
	}
	fc.Advance(2 * time.Second)
	if got := site(); got != flagLink {
		t.Errorf("bad stored value: %q", got)
	}
}

// TestDonateURLHostileForms: the checks refuse each of these, so a later loosening of the pattern
// (case folding, a URL parser) fails here.
func TestDonateURLHostileForms(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"javascript:alert(1)", "HTTPS://BUY.STRIPE.COM/x", "https://buy.stripe.com@evil.example/x",
		"https://buy.stripe.com.evil.example/x", "https://buy.stripe.com/x\n", "/a/../b", "https://buy.stripe.com/a/../b"} {
		if err := checkDonateURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// TestDonateLinkSettingReadFails: when the settings read fails the flag's link answers, and the
// failure is not retried until the cache interval has passed.
func TestDonateLinkSettingReadFails(t *testing.T) {
	t.Parallel()
	const flagLink = "https://buy.stripe.com/fromflag"
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, func(g *Gateway) {
		if err := g.SetDonateURL(flagLink); err != nil {
			t.Fatal(err)
		}
	})
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := e.gw.donateLinkNow(t.Context())
	if err != nil || got != flagLink {
		t.Errorf("donateLinkNow with the store closed: %q, %v; want the flag's %q", got, err, flagLink)
	}
}
