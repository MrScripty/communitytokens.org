package plugin

import "unicode/utf8"

// ForbiddenRune reports the code points refused wherever they stand in a tool call's arguments and
// its result: U+0000 to U+001F other than tab, line feed and carriage return, U+007F, the direction
// marks U+061C, U+200E and U+200F, the separators U+2028 and U+2029, the bidirectional overrides
// U+202A to U+202E, the isolates U+2066 to U+2069, and the invisible characters U+200B, U+2060 and
// U+FEFF. The joiners U+200C and U+200D pass: Persian spelling and emoji sequences use them. The
// tag block U+E0000 to U+E007F follows TextScan's rule. The gateway's args-control rule and the
// node's result scan both read this one list through TextScan.
func ForbiddenRune(r rune) bool {
	switch {
	case r < 0x20:
		return r != '\t' && r != '\n' && r != '\r'
	case r == 0x7f, r == 0x061c, r == 0x200b, r == 0x2028, r == 0x2029, r == 0x2060, r == 0xfeff:
		return true
	case r == 0x200e, r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

const (
	tagFlag   = 0x1f3f4 // WAVING BLACK FLAG, the base of an emoji tag sequence
	tagCancel = 0xe007f // CANCEL TAG, which ends one
	// maxTagSpec is the most tag characters a sequence holds: a subdivision id in CLDR is a region
	// of two letters or three digits and a suffix of one to four letters or digits.
	maxTagSpec = 7
)

// tagSpec reports a tag digit U+E0030 to U+E0039 or a tag small letter U+E0061 to U+E007A.
func tagSpec(r rune) bool {
	return r >= 0xe0030 && r <= 0xe0039 || r >= 0xe0061 && r <= 0xe007a
}

// TextScan applies the text rule to runes one at a time. A tag character U+E0000 to U+E007F passes
// only inside an emoji tag sequence (Unicode UTS #51): U+1F3F4, then one to seven tag digits or
// small letters, then U+E007F, as in the flags of England, Scotland and Wales. A tag character
// anywhere else is refused, and so is a sequence that does not end with U+E007F. The zero value
// is ready; start a new one for each separate text.
type TextScan struct {
	afterFlag bool // the previous rune was U+1F3F4
	inTags    int  // tag characters read in the open sequence; 0 when none is open
}

// Refuses reports whether r, read after the runes before it, breaks the rule.
func (s *TextScan) Refuses(r rune) bool {
	if s.inTags > 0 {
		switch {
		case r == tagCancel:
			s.inTags = 0
			return false
		case tagSpec(r) && s.inTags < maxTagSpec:
			s.inTags++
			return false
		}
		s.inTags = 0
		return true
	}
	if s.afterFlag {
		s.afterFlag = false
		if tagSpec(r) {
			s.inTags = 1
			return false
		}
	}
	if r == tagFlag {
		s.afterFlag = true
		return false
	}
	return r >= 0xe0000 && r <= 0xe007f || ForbiddenRune(r)
}

// Unfinished reports whether a tag sequence is open: text that ends here breaks the rule.
func (s *TextScan) Unfinished() bool { return s.inTags > 0 }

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
