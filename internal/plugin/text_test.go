package plugin

import "testing"

// TestForbiddenRune pins the list the gateway's args-control rule and the node's result scan share,
// with each range's edges.
func TestForbiddenRune(t *testing.T) {
	refused := []rune{0x00, 0x01, 0x08, 0x0b, 0x0c, 0x0e, 0x1f, 0x7f, 0x061c, 0x200b, 0x200c, 0x200d, 0x200e, 0x200f,
		0x2028, 0x2029, 0x202a, 0x202e, 0x2060, 0x2066, 0x2069, 0xfeff, 0xe0000, 0xe0001, 0xe0061, 0xe007f}
	passed := []rune{'\t', '\n', '\r', ' ', 'a', 0x80, 0x061b, 0x061d, 0x200a, 0x2027, 0x202f, 0x205f, 0x2061, 0x2065,
		0x206a, 0xfefe, 0xff00, 0xdffff, 0xe0080, 0x1f600, 'é'}
	for _, r := range refused {
		if !ForbiddenRune(r) {
			t.Errorf("ForbiddenRune(%U) = false, want true", r)
		}
	}
	for _, r := range passed {
		if ForbiddenRune(r) {
			t.Errorf("ForbiddenRune(%U) = true, want false", r)
		}
	}
}

func TestSafeText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"empty", "", true},
		{"ordinary text with tab and line ends", "héllo\tworld\r\n世界 😀", true},
		{"a NUL", "a\x00b", false},
		{"an escape", "a\x1bb", false},
		{"delete", "a\x7fb", false},
		{"invalid UTF-8", "a\xffb", false},
		{"a cut sequence", "a\xe2\x80", false},
		{"right-to-left override", "a\u202eb", false},
		{"zero-width space", "a\u200bb", false},
		{"byte order mark", "\ufeffa", false},
		{"a tag character", "a\U000e0041", false},
		{"line separator", "a\u2028b", false},
	}
	for _, c := range cases {
		if got := SafeText(c.text); got != c.want {
			t.Errorf("%s: SafeText = %v, want %v", c.name, got, c.want)
		}
	}
}
