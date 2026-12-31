package agent

import "testing"

func TestCheckServerRefusesIP(t *testing.T) {
	t.Parallel()
	accept := []struct {
		in   string
		want string
	}{
		{"https://communitytokens.org", "https://communitytokens.org"},
		{"https://frankfurt.communitytokens.org/", "https://frankfurt.communitytokens.org"},
		{"https://gateway.example.org:8443", "https://gateway.example.org:8443"},
		{"https://gateway.local:8443", "https://gateway.local:8443"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"https://127.0.0.1:8443", "https://127.0.0.1:8443"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"https://[::1]:8443", "https://[::1]:8443"},
		{"http://localhost:8080", "http://localhost:8080"},
		{"https://localhost:8443", "https://localhost:8443"},
	}
	for _, tc := range accept {
		got, err := checkServer(tc.in)
		if err != nil {
			t.Errorf("checkServer(%q) failed: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("checkServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	refuse := []string{
		"https://35.183.74.165",
		"https://35.183.74.165:443",
		"https://192.0.2.10:8443",
		"https://10.0.0.5",
		"https://[2001:db8::1]",
		"https://[2001:db8::1]:8443",
		"https://[::ffff:192.0.2.10]",
		"https://599214757",
		"https://0x23b74aa5",
		"https://043.0267.0112.0245",
	}
	for _, in := range refuse {
		got, err := checkServer(in)
		if err == nil {
			t.Errorf("checkServer(%q) = %q, want error refusing IP address", in, got)
		}
	}
}
