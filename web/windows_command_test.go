package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestWindowsCommand: the fourth joining step gives whoever has a PC the steps of docs/windows.md, letter for letter, with
// the address of the gateway and the code in their places. Its tab stands beside the one for a Mac or Linux.
func TestWindowsCommand(t *testing.T) {
	doc, err := os.ReadFile("../docs/windows.md")
	if err != nil {
		t.Fatal(err)
	}
	inDoc := regexp.MustCompile("(?s)```powershell\n(.*?)\n```").FindStringSubmatch(string(doc))
	onPage := regexp.MustCompile("(?s)const WINDOWS = String\\.raw`(.*?)`;").FindStringSubmatch(read(t, "app.js"))
	if inDoc == nil || onPage == nil {
		t.Fatal("docs/windows.md or app.js lacks the steps for a PC")
	}
	if got, want := onPage[1], strings.Replace(inDoc[1], "'https://communitytokens.org'", "'SERVER'", 1); got != want {
		t.Errorf("app.js has other steps for a PC than docs/windows.md:\n%s\nwant\n%s", got, want)
	}
	page := parsePage(t, "index.html", read(t, "index.html"))
	for _, want := range []struct{ id, tab string }{{"command", "system:unix"}, {"command-windows", "system:windows"}} {
		code := page.find(byID(want.id))
		if len(code) != 1 {
			t.Fatalf("index.html has %d of #%s", len(code), want.id)
		}
		if leaf := code[0].parent.parent; leaf.attr["data-leaf"] != want.tab {
			t.Errorf("#%s lies behind the tab %q, want %q", want.id, leaf.attr["data-leaf"], want.tab)
		}
	}
}
