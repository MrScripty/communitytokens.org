package plugin

import "unicode/utf8"

// ForbiddenRune reports the code points refused wherever they stand in a tool call's arguments and
// its result: C0 controls except tab, line feed and carriage return, DEL, direction marks and
// overrides, line separators, and characters that draw nothing. The joiners U+200C and U+200D and
// the emoji variation selectors U+FE0E and U+FE0F pass singly, and the tag block follows TextScan's
// rule. The gateway's args-control rule and the node's result scan read this list through TextScan.
func ForbiddenRune(r rune) bool {
	switch {
	case r < 0x20: // C0 controls
		return r != '\t' && r != '\n' && r != '\r'
	case r == 0x7f, r == 0xad, r == 0x034f, r == 0x061c, r == 0x115f, r == 0x1160: // DEL, soft hyphen, fillers, Arabic letter mark
		return true
	case r >= 0x180b && r <= 0x180f: // Mongolian format characters
		return true
	case r == 0x200b, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029: // zero-width space, direction marks, line separators
		return true
	case r >= 0x202a && r <= 0x202e: // bidirectional overrides
		return true
	case r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x206f: // word joiner, invisible operators, isolates, deprecated formats
		return true
	case r == 0x3164, r == 0xfeff, r == 0xffa0: // fillers and the byte order mark
		return true
	case r >= 0xfff9 && r <= 0xfffb: // interlinear annotation
		return true
	case r >= 0x1d173 && r <= 0x1d17a: // musical formatting
		return true
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return true
	}
	return false
}

const (
	tagFlag   = 0x1f3f4 // WAVING BLACK FLAG, the base of an emoji tag sequence
	tagCancel = 0xe007f // CANCEL TAG, which ends one
	tagBase   = 0xe0000 // a tag character is its ASCII letter plus this
)

// tagFlags are the tag letters of the three emoji tag sequences in Unicode's recommended set: the
// flags of England, Scotland and Wales.
var tagFlags = [...]string{"gbeng", "gbsct", "gbwls"}

// TextScan applies the text rule to runes one at a time. A tag character U+E0000 to U+E007F passes
// only inside one of the three emoji tag sequences (Unicode UTS #51): U+1F3F4, the tag letters of
// gbeng, gbsct or gbwls, then U+E007F. A tag character anywhere else is refused, and so is a
// sequence that does not end with U+E007F. A joiner U+200C or U+200D directly after a joiner is
// refused. The zero value is ready; start a new one for each separate text.
type TextScan struct {
	afterFlag bool   // the previous rune was U+1F3F4
	tags      string // the tag letters read in the open sequence; empty when none is open
	joiner    bool   // the previous rune was a joiner
}

// tagPrefix reports whether letters begin one of the three flags.
func tagPrefix(letters string) bool {
	for _, f := range tagFlags {
		if len(letters) <= len(f) && f[:len(letters)] == letters {
			return true
		}
	}
	return false
}

// Refuses reports whether r, read after the runes before it, breaks the rule.
func (s *TextScan) Refuses(r rune) bool {
	prevJoiner := s.joiner
	s.joiner = r == 0x200c || r == 0x200d
	if s.joiner && prevJoiner {
		return true
	}
	letter := r - tagBase
	if s.tags != "" {
		if r == tagCancel {
			done := slicesContainsFlag(s.tags)
			s.tags = ""
			return !done
		}
		if letter >= 'a' && letter <= 'z' && tagPrefix(s.tags+string(letter)) {
			s.tags += string(letter)
			return false
		}
		s.tags = ""
		return true
	}
	if s.afterFlag {
		s.afterFlag = false
		if letter >= 'a' && letter <= 'z' && tagPrefix(string(letter)) {
			s.tags = string(letter)
			return false
		}
	}
	if r == tagFlag {
		s.afterFlag = true
		return false
	}
	return r >= 0xe0000 && r <= 0xe007f || ForbiddenRune(r)
}

// slicesContainsFlag reports whether letters are the whole tag letters of one of the three flags.
func slicesContainsFlag(letters string) bool {
	for _, f := range tagFlags {
		if letters == f {
			return true
		}
	}
	return false
}

// Unfinished reports whether a tag sequence is open: text that ends here breaks the rule.
func (s *TextScan) Unfinished() bool { return s.tags != "" }

// SafeText reports whether s is valid UTF-8 that keeps TextScan's rule.
func SafeText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	var sc TextScan
	for _, r := range s {
		if sc.Refuses(r) {
			return false
		}
	}
	return !sc.Unfinished()
}
