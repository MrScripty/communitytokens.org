// The messenger's Markdown in headless Chrome, against a real gateway, a real agent and the stub
// engine: an answer with each element of the subset, an answer that tries markup, and an answer
// whose bold run and code fence arrive across chunks. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run ChatMarkdown ./test/browser/
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/agent"
)

// chatBoxHost starts a site, the stub engine and an enrolled agent, and opens the box host in a
// new tab with a key in its address, connected.
func chatBoxHost(t *testing.T, vp chatViewport, s *chatSite) (*chatEngine, *chatTab) {
	t.Helper()
	eng, p, _ := chatBoxHostWith(t, vp, s, nil)
	return eng, p
}

// chatBoxHostWith is chatBoxHost that runs tune on the stub engine before the agent enrolls, when
// tune is not nil, and also returns the consumer key the tab holds.
func chatBoxHostWith(t *testing.T, vp chatViewport, s *chatSite, tune func(*chatEngine)) (*chatEngine, *chatTab, string) {
	t.Helper()
	eng := startChatEngine(t)
	if tune != nil {
		tune(eng)
	}
	out := &chatBuffer{}
	env := chatEnroll(t, s, eng.url, out)
	runCtx, stopAgent := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		if err := agent.Run(runCtx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() {
		stopAgent()
		<-ran
	})
	var k struct {
		Key string `json:"key"`
	}
	chatPost(t, s, "/api/keys", map[string]any{"accept": true, "label": "messenger"}, nil, &k)
	p := newChatTab(t, vp)
	p.open(s.boxOrigin + "/#k=" + k.Key)
	p.wait("connected", `document.fonts.status === "loaded" && document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`,
		10*time.Second)
	return eng, p, k.Key
}

// jsAnswerTree is the last answer's DOM in short: an element as tag[.class][(start=N)][children],
// a text node as its JSON string.
const jsAnswerTree = `(() => {
	const t = [...document.querySelectorAll(".convo:not([hidden]) .them .text")].pop();
	if (!t) return "no answer";
	const ser = (n) => n.nodeType === Node.TEXT_NODE ? JSON.stringify(n.data) :
		n.tagName.toLowerCase() + (n.className ? "." + n.className : "") +
		(n.hasAttribute("start") ? "(start=" + n.getAttribute("start") + ")" : "") +
		"[" + [...n.childNodes].map(ser).join(",") + "]";
	return [...t.childNodes].map(ser).join(",");
})()`

// js is s as JSON.stringify writes it: <, > and & as they are.
func js(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// tree waits up to d for the last answer's tree to read want, and fails with what it reads.
func (p *chatTab) tree(what, want string, d time.Duration) {
	p.t.Helper()
	if !p.waitOr(what, jsAnswerTree+` === `+js(want), d) {
		p.t.Errorf("%s: the answer reads\n%s\nwant\n%s", what, p.eval("answer tree", jsAnswerTree), want)
	}
}

func TestChatMarkdown(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	for _, vp := range []chatViewport{
		{name: "markdown-1920x1080", width: 1920, height: 1080, scale: 1},
		{name: "markdown-390x844", width: 390, height: 844, scale: 2, mobile: true},
	} {
		t.Run(vp.name, func(t *testing.T) { markdownWalk(t, vp) })
	}
}

func markdownWalk(t *testing.T, vp chatViewport) {
	s := startChatSite(t)
	eng, p := chatBoxHost(t, vp, s)
	wide := "print(\"hello\")  # " + strings.Repeat("wide ", 40)

	// 1. Each element of the subset, in one answer that arrives in three chunks.
	const ask = "Show **Markdown**, please."
	eng.answer(ask, false,
		"# Three things to see\n\nVancouver has **Stanley Park**, *Granville Island* and `Gastown`.\nIt rains often.\n\n",
		"- **Stanley Park**: the seawall\n- Granville Island\n  - the public market\n\n1. Walk the seawall\n2. Eat at the market\n\n",
		"See [the city's site](https://vancouver.ca) for hours.\n\n```python\n"+wide+"\n```\n\n3. Take the SeaBus\n")
	p.send(ask, false)
	p.waitAnswered(1, 15*time.Second)
	p.tree("the elements", `p[strong["Three things to see"]],`+
		`p["Vancouver has ",strong["Stanley Park"],", ",em["Granville Island"]," and ",code["Gastown"],".\nIt rains often."],`+
		`ul[li[strong["Stanley Park"],": the seawall"],li["Granville Island",ul[li["the public market"]]]],`+
		`ol[li["Walk the seawall"],li["Eat at the market"]],`+
		`p["See the city's site (https://vancouver.ca) for hours."],`+
		`pre.code[code[`+js(wide)+`]],`+
		`ol(start=3)[li["Take the SeaBus"]]`, 5*time.Second)
	// The person's own message stays as typed.
	if got := p.eval("your line", `(() => { const t = [...document.querySelectorAll(".convo:not([hidden]) .you .text")].pop();
		return t.children.length + " " + t.textContent; })()`); got != "0 "+ask {
		t.Errorf("your line %q, want plain text %q", got, ask)
	}
	// A wide code line scrolls inside its block, in monospace; the transcript does not scroll sideways.
	code := p.eval("code block", `(() => { const c = document.querySelector(".convo:not([hidden]) pre.code"), cs = getComputedStyle(c),
		tr = document.querySelector("#transcript");
		return [cs.overflowX, cs.whiteSpace, c.scrollWidth > c.clientWidth, tr.scrollWidth <= tr.clientWidth,
			/mono|Menlo|Consolas/.test(cs.fontFamily)].join(" "); })()`)
	if code != "auto pre true true true" {
		t.Errorf("code block: overflow-x, white-space, scrolls, transcript fits, monospace: %q", code)
	}
	checkChatPage(t, p)
	p.snap("elements", "")
	p.snap("transcript", "#transcript")

	// 2. Markup and a script address in an answer stay text: no element outside the subset, no
	// attribute but class, and the characters as the model sent them. The one exception is start
	// on a numbered list that begins past 1: the renderer sets it as a number, from parseInt of at
	// most 9 digits, so no text from the answer can reach it.
	const inject = "Try some markup."
	eng.answer(inject, false,
		`<img src=x onerror="window.__xss=1"> <script>window.__xss=2</script> [x](javascript:window.__xss=3) `+
			`&amp; &lt;b&gt; <b>bold</b> **<i>held</i>**`,
		"\n\n```html\n<script>window.__xss=4</script>\n```\n")
	p.send(inject, false)
	p.waitAnswered(2, 15*time.Second)
	p.tree("markup as text", `p[`+js(`<img src=x onerror="window.__xss=1"> <script>window.__xss=2</script> x (javascript:window.__xss=3) `+
		`&amp; &lt;b&gt; <b>bold</b> `)+`,strong[`+js("<i>held</i>")+`]],`+
		`pre.code[code[`+js("<script>window.__xss=4</script>")+`]]`, 5*time.Second)
	if bad := chatRun(p, "elements and attributes", chromedp.Evaluate[[]string](`(() => {
		const out = [];
		for (const t of document.querySelectorAll(".convo:not([hidden]) .them .text")) {
			for (const e of t.querySelectorAll("*")) {
				if (!["P", "STRONG", "EM", "CODE", "PRE", "UL", "OL", "LI"].includes(e.tagName)) out.push("element " + e.tagName);
				for (const a of e.attributes) if (a.name !== "class" && !(e.tagName === "OL" && a.name === "start")) out.push(e.tagName + " " + a.name);
			}
		}
		if (window.__xss !== undefined) out.push("ran " + window.__xss);
		return out; })()`)); len(bad) > 0 {
		t.Errorf("the answers hold %q", bad)
	}
	if got := p.eval("attributes in the markup answer", `[...[...document.querySelectorAll(".convo:not([hidden]) .them .text")].pop()
		.querySelectorAll("*")].flatMap(e => [...e.attributes].map(a => a.name)).filter(n => n !== "class").join(" ")`); got != "" {
		t.Errorf("the markup answer has attributes %q", got)
	}
	p.collectCSP()
	p.mu.Lock()
	if len(p.csp) > 0 {
		t.Errorf("CSP violations: %q", p.csp)
	}
	p.mu.Unlock()

	// 3. A bold run and a code fence split across chunks: each shows as typed until it closes.
	const stream = "Stream it."
	eng.answer(stream, true, "The capital is **Vic", "toria**.\n\n```py", "thon\nprint(1)\n``", "`\nDone.")
	p.send(stream, false)
	bold := `p["The capital is ",strong["Victoria"],"."]`
	p.tree("an open bold run", `p["The capital is **Vic"]`, 10*time.Second)
	eng.step <- struct{}{}
	p.tree("the bold run closed, the fence open", bold+`,p["`+"```"+`py"]`, 5*time.Second)
	eng.step <- struct{}{}
	p.tree("the fence still open", bold+`,p[`+js("```python\nprint(1)\n``")+`]`, 5*time.Second)
	eng.step <- struct{}{}
	p.waitAnswered(3, 15*time.Second)
	p.tree("the fence closed", bold+`,pre.code[code["print(1)"]],p["Done."]`, 5*time.Second)
	p.snap("streamed", "")

	if m := p.metas(); len(m) != 3 || !regexp.MustCompile(`^21 prompt and 4 completion tokens`).MatchString(m[2]) {
		t.Errorf("token lines %q", m)
	}

	// 4. A fence still open when the answer ends, cut off at the token limit or by Stop: the open
	// part shows as code from then on, since no closing fence can come.
	const cut = "Cut it off."
	eng.answer(cut, false, "Here is the code:\n\n```python\nprint(1)\n", "print(2)")
	p.send(cut, false)
	p.waitAnswered(4, 15*time.Second)
	p.tree("a fence open at the end", `p["Here is the code:"],pre.code[code["print(1)\nprint(2)"]]`, 5*time.Second)
	const stop = "Stop it."
	eng.answer(stop, true, "Start:\n\n```sh\necho one", "\necho two")
	p.send(stop, false)
	p.tree("a fence open while it streams", `p["Start:"],p[`+js("```sh\necho one")+`]`, 10*time.Second)
	p.click("#stop")
	p.wait("Stopped.", jsMetas+`.includes("Stopped.")`, 5*time.Second)
	p.tree("a fence open at Stop", `p["Start:"],pre.code[code["echo one"]]`, 5*time.Second)
	p.snap("open-fences", "")

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pr := range p.problems {
		t.Error(pr)
	}
}
