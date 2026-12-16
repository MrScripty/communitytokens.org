package plugin

import (
	"strings"
	"unicode/utf8"
)

// ForbiddenRune reports the code points that stay out of a tool call's arguments and its result:
// U+0000 to U+001F other than tab, line feed and carriage return, U+007F, the direction marks
// U+061C, U+200E and U+200F, the separators U+2028 and U+2029, the bidirectional overrides U+202A
// to U+202E, the isolates U+2066 to U+2069, the zero-width characters U+200B, U+200C, U+200D,
// U+2060 and U+FEFF, and the tag block U+E0000 to U+E007F. The gateway's args-control rule and the
// node's result scan both read this one list.
func ForbiddenRune(r rune) bool {
	switch {
	case r < 0x20:
		return r != '\t' && r != '\n' && r != '\r'
	case r == 0x7f, r == 0x061c, r == 0x2028, r == 0x2029, r == 0x2060, r == 0xfeff:
		return true
	case r >= 0x200b && r <= 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	case r >= 0xe0000 && r <= 0xe007f:
		return true
	}
	return false
}

// SafeText reports whether s is valid UTF-8 that holds no ForbiddenRune.
func SafeText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, ForbiddenRune) < 0
}
