package plugin

import (
	"unicode"
	"unicode/utf8"
)

// ForbiddenRune reports the code points refused wherever they stand in a tool call's arguments and
// its result, read from Go's Unicode tables so the set follows Unicode: every control (Cc) except
// tab, line feed and carriage return; the line and paragraph separators; and every character that
// draws nothing, which is the format characters (Cf), Other_Default_Ignorable_Code_Point (assigned
// and reserved, such as U+2065, U+FFF0 to U+FFF8 and the rest of plane 14) and the variation
// selectors. This covers every Default_Ignorable_Code_Point, the interlinear annotations and the
// Egyptian hieroglyph format controls. Three groups pass here and follow TextScan's rules: the
// joiners U+200C and U+200D, the variation selectors U+FE00 to U+FE0F and the tag block U+E0000 to
// U+E007F. The prepended concatenation marks, such as U+0600, pass: each draws a sign over the
// digits after it. The gateway's args-control rule and the node's result scan read this through
// TextScan.
func ForbiddenRune(r rune) bool {
	switch {
	case r == '\t', r == '\n', r == '\r':
		return false
	case r == 0x2028, r == 0x2029: // line and paragraph separators
		return true
	case r == 0x200c, r == 0x200d, r >= 0xfe00 && r <= 0xfe0f, r >= 0xe0000 && r <= 0xe007f:
		return false // TextScan's rules
	case unicode.Is(unicode.Prepended_Concatenation_Mark, r):
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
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
// refused. A variation selector U+FE00 to U+FE0F passes only directly after a character that draws
// something: a letter, a digit, a punctuation mark or a symbol. A selector after a selector, a
// joiner, a space, a mark or the start of the text is refused, so at most two invisible
// characters, a selector and a joiner, follow each visible one. The zero value is ready; start a
// new one for each separate text.
type TextScan struct {
	afterFlag bool   // the previous rune was U+1F3F4
	tags      string // the tag letters read in the open sequence; empty when none is open
	joiner    bool   // the previous rune was a joiner
	draws     bool   // the previous rune was a letter, digit, punctuation mark or symbol
}

// drawsGlyph reports whether r is a letter, a digit, a punctuation mark or a symbol: a character
// that draws something on its own, which a variation selector may follow.
func drawsGlyph(r rune) bool {
	return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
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
	prevJoiner, prevDraws := s.joiner, s.draws
	s.joiner = r == 0x200c || r == 0x200d
	s.draws = drawsGlyph(r)
	if s.joiner && prevJoiner {
		return true
	}
	if r >= 0xfe00 && r <= 0xfe0f && !prevDraws {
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
