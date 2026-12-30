package gateway

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// teamNames are what the site's own team is called (ADR 0105), beside a name that has "sysop" or the site's name in it.
var teamNames = map[string]bool{"admin": true, "administrator": true, "bbs": true, "gateway": true, "help": true, "helpdesk": true, "moderator": true,
	"operator": true, "security": true, "staff": true, "steward": true, "support": true, "team": true}

const errMsgTeamName = "this name is kept for the site's own team: choose another"

// teamName tells whether a name sounds like the site's own team: a new box and a guest of a room choose another one.
// Case, spaces, signs, a "the" before it, and a "team" or a number after it make no difference.
func teamName(name string) bool {
	plain := strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(name))
	if strings.Contains(plain, "sysop") || strings.Contains(plain, "communitytokens") {
		return true
	}
	plain = strings.TrimRight(strings.TrimPrefix(plain, "the"), "0123456789")
	return teamNames[plain] || teamNames[strings.TrimSuffix(plain, "team")]
}
