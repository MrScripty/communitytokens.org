package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var officialAccounts = []struct{ name, url string }{
	{"X", "https://x.com/communitytokens"},
	{"Bluesky", "https://bsky.app/profile/communitytokens.org"},
	{"YouTube", "https://www.youtube.com/@communitytokens"},
	{"Twitch", "https://www.twitch.tv/communitytokens"},
	{"LinkedIn", "https://www.linkedin.com/showcase/communitytokens/"},
}

// TestFootSaysWhatATokenIs: the foot of every page in the frame says what a token is, and lists our official
// accounts as text links that open a tab of their own.
func TestFootSaysWhatATokenIs(t *testing.T) {
	accounts := make([]string, 0, len(officialAccounts))
	for _, a := range officialAccounts {
		accounts = append(accounts, `<a href="`+a.url+`" target="_blank" rel="noopener noreferrer">`+a.name+`</a>`)
	}
	for file, page := range allPages(t) {
		if !framed(file) {
			continue
		}
		foot := regexp.MustCompile(`(?s)<footer.*?</footer>`).FindString(squash(page))
		for _, want := range []string{
			`<p>A token is a small piece of text, often part of a word, that a model reads or writes.</p>`,
			`<p>Our official accounts: ` + strings.Join(accounts, " · ") + `</p>`,
		} {
			if !strings.Contains(foot, want) {
				t.Errorf("the foot of %s lacks %q", file, want)
			}
		}
	}
}

// TestReadmeAccountsAndPrompts: the README lists the same accounts and says what happens to prompts.
func TestReadmeAccountsAndPrompts(t *testing.T) {
	b, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	accounts := make([]string, 0, len(officialAccounts))
	for _, a := range officialAccounts {
		accounts = append(accounts, "["+a.name+"]("+a.url+")")
	}
	for _, want := range []string{
		"**Our official accounts:** " + strings.Join(accounts, " · "),
		"The gateway stores no prompt or answer text. The computer that answers can read your prompt. Counts and timings feed live stats, badges and the Hall of Fame.",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md lacks %q", want)
		}
	}
	for name, page := range map[string]string{"README.md": readme, "browser-node.html": read(t, "browser-node.html")} {
		if strings.Contains(strings.ToLower(page), "prompts stay private") {
			t.Errorf("%s says prompts stay private: the computer that answers can read them", name)
		}
	}
}
