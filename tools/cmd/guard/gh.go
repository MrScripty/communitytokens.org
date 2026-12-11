package main

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const ghForm = "`gh <group> <verb>` from the guard's list, such as gh pr view, gh pr create, gh pr comment or gh issue comment"

// gh applies H1 and H2.
func (c *checker) gh(args []field) {
	if len(args) == 0 {
		return
	}
	first := args[0]
	if first.dyn {
		c.deny("W3", "gh's group and verb must be written out", ghForm)
		return
	}
	switch first.val {
	case "--version", "version", "status", "help", "-h", "--help":
		return
	case "api":
		c.ghAPI(args[1:])
		return
	default:
	}
	if strings.HasPrefix(first.val, "-") {
		c.denyf("H1", "the flag after the verb, as in gh pr view 5 -R owner/repo", "gh %s comes before the group and verb", first.val)
		return
	}
	verbs, ok := ghPairs[first.val]
	if !ok {
		c.denyf("H2", ghForm, "gh %s is not on the guard's list (aliases and extensions included)", first.val)
		return
	}
	if verbs == nil || len(args) == 1 {
		return // gh browse, or a group's help
	}
	verb := args[1]
	if verb.dyn {
		c.deny("W3", "gh's verb must be written out", ghForm)
		return
	}
	for _, a := range args[1:] {
		if !a.dyn && (a.val == "-h" || a.val == "--help") {
			return
		}
	}
	if strings.HasPrefix(verb.val, "-") {
		c.denyf("H1", "the flag after the verb", "gh %s %s comes before the verb", first.val, verb.val)
		return
	}
	if !verbs["*"] && !verbs[verb.val] {
		c.denyf("H2", ghForm, "gh %s %s is not on the guard's list; merging, closing, releases, workflows, secrets and settings are Sev's", first.val, verb.val)
		return
	}
	if first.val == "auth" {
		for _, a := range args[2:] {
			if !a.dyn && (a.val == "-t" || a.val == "--show-token" || (strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--") && strings.Contains(a.val, "t"))) {
				c.deny("H2", "gh auth status --show-token prints the token", "`gh auth status`")
				return
			}
		}
	}
	if first.val == "pr" && (verb.val == "checkout" || verb.val == "co") {
		c.moved(c.gitHere())
	}
}

// apiWrite is one API_WRITES row.
type apiWrite struct {
	method string
	re     *regexp.Regexp
}

const (
	rSeg = `(\{owner\}|\{repo\}|[A-Za-z0-9_.-]+)`
	nSeg = `([0-9]+|` + numSlot + `)`
	// numSlot stands for one whole double-quoted parameter in a write path.
	numSlot = "\x01N\x01"
)

var apiWrites = []apiWrite{
	{"POST", regexp.MustCompile(`^repos/` + rSeg + `/` + rSeg + `/pulls/` + nSeg + `/comments/` + nSeg + `/replies$`)},
	{"POST", regexp.MustCompile(`^repos/` + rSeg + `/` + rSeg + `/pulls/` + nSeg + `/comments$`)},
	{"POST", regexp.MustCompile(`^repos/` + rSeg + `/` + rSeg + `/pulls/` + nSeg + `/reviews$`)},
	{"POST", regexp.MustCompile(`^repos/` + rSeg + `/` + rSeg + `/issues/` + nSeg + `/comments$`)},
	{"PATCH", regexp.MustCompile(`^repos/` + rSeg + `/` + rSeg + `/(issues|pulls)/comments/` + nSeg + `$`)},
}

const apiForm = "`gh api repos/{owner}/{repo}/pulls/N/comments/ID/replies -f body=...` and the other comment and review endpoints, or a GET"

var mutationRE = regexp.MustCompile(`(?i)\bmutation\b`)

// ghAPI applies H3 to H7.
func (c *checker) ghAPI(args []field) {
	var method *field
	methods := 0
	var fields []field // -f/-F/--raw-field/--field values
	inputs := 0
	var endpoints []field
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.dyn {
			if strings.HasPrefix(a.prefix, "-") {
				name, _, hasEq := strings.Cut(a.prefix, "=")
				if !hasEq || !ghAPILongValue[name] || name == "--method" {
					c.denyf("H3", apiForm, "gh api flag %s is not written out", a.show())
					return
				}
				if a.split {
					c.denyf("W3", "the value in double quotes", "the value %s can split into several words", a.show())
					return
				}
				switch name {
				case "--raw-field", "--field":
					fields = append(fields, field{dyn: true, prefix: strings.TrimPrefix(a.prefix, name+"="), split: a.split, word: a.word})
				case "--input":
					inputs++
				case "--header":
					c.ghHeader(field{dyn: true, prefix: strings.TrimPrefix(a.prefix, name+"="), word: a.word})
				default:
				}
				continue
			}
			endpoints = append(endpoints, a)
			continue
		}
		v := a.val
		if v == "-h" || v == "--help" {
			return
		}
		if !strings.HasPrefix(v, "-") || v == "-" {
			endpoints = append(endpoints, a)
			continue
		}
		name, val, hasEq := strings.Cut(v, "=")
		var value field
		switch {
		case ghAPIFlags[v]:
			continue
		case ghAPIShortValue[v] || ghAPILongNoEq[v] || (ghAPILongValue[name] && !hasEq):
			if i+1 >= len(args) {
				c.denyf("H3", apiForm, "gh api %s has no value", v)
				return
			}
			i++
			value = args[i]
		case ghAPILongValue[name] && hasEq:
			value = field{val: val}
		default:
			c.denyf("H3", apiForm, "gh api %s is not on the guard's list of exact flag spellings (no clusters, no glued values)", v)
			return
		}
		if value.dyn && value.split {
			c.denyf("W3", "the value in double quotes", "the value %s can split into several words", value.show())
			return
		}
		switch name {
		case "-X", "--method":
			methods++
			method = &value
		case "-f", "-F", "--raw-field", "--field":
			fields = append(fields, value)
		case "-H", "--header":
			c.ghHeader(value)
		case "--input":
			inputs++
		default:
		}
		if c.err != nil {
			return
		}
	}
	if methods > 1 {
		c.deny("H3", "gh api takes the method once", apiForm)
		return
	}
	if len(endpoints) != 1 {
		c.denyf("H3", apiForm, "gh api takes exactly one endpoint, not %d", len(endpoints))
		return
	}
	verb := "GET"
	switch {
	case method != nil && method.dyn:
		c.deny("W3", "the gh api method is not written out", apiForm)
		return
	case method != nil:
		verb = strings.ToUpper(method.val)
	case len(fields) > 0 || inputs > 0:
		verb = "POST"
	default:
	}
	ep := endpoints[0]
	if ep.dyn {
		c.dynamicEndpoint(ep, verb, fields)
		return
	}
	path, host := normalEndpoint(ep.val)
	if isGraphQL(path) {
		c.graphql(fields, inputs)
		return
	}
	if verb == "GET" || verb == "HEAD" {
		return
	}
	c.apiWrite(verb, path, host)
}

func (c *checker) ghHeader(h field) {
	text := strings.ToLower(h.val)
	if h.dyn {
		text = strings.ToLower(h.prefix)
	}
	if !strings.HasPrefix(text, "accept:") && !strings.HasPrefix(text, "x-github-api-version:") {
		c.deny("H3", "gh api headers are limited to Accept: and X-GitHub-Api-Version:", apiForm)
	}
}

// normalEndpoint drops https://api.github.com/, the leading slash, the
// query and the fragment. host is "" for api.github.com.
func normalEndpoint(ep string) (path, host string) {
	if scheme, rest, ok := strings.Cut(ep, "://"); ok {
		h, p, _ := strings.Cut(rest, "/")
		if !strings.EqualFold(scheme, "https") || !strings.EqualFold(h, "api.github.com") {
			host = scheme + "://" + h
		}
		ep = p
	}
	if i := strings.IndexAny(ep, "?#"); i >= 0 {
		ep = ep[:i]
	}
	return strings.TrimPrefix(ep, "/"), host
}

// isGraphQL reports a path that resolves to graphql, however it is spelled.
func isGraphQL(path string) bool {
	var segs []string
	for _, s := range strings.Split(path, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(segs) > 0 {
				segs = segs[:len(segs)-1]
			}
		default:
			segs = append(segs, s)
		}
	}
	return len(segs) == 1 && strings.EqualFold(segs[0], "graphql")
}

// apiWrite is H4 and H6 for a static endpoint.
func (c *checker) apiWrite(verb, path, host string) {
	if host != "" {
		c.denyf("H4", apiForm, "gh api writes go to api.github.com only, not %s", host)
		return
	}
	if strings.Contains(path, "%") {
		c.deny("H4", "a gh api write path holds %", apiForm)
		return
	}
	for _, s := range strings.Split(path, "/") {
		if s == "" || s == "." || s == ".." {
			c.denyf("H4", apiForm, "the gh api write path %q has an empty, . or .. segment", path)
			return
		}
	}
	for _, w := range apiWrites {
		if w.method == verb && w.re.MatchString(path) {
			return
		}
	}
	c.denyf("H6", apiForm, "gh api %s %s is not on the guard's list of writes; merges, contents, refs, settings, issues and pulls are Sev's or go through gh pr and gh issue", verb, strings.ReplaceAll(path, numSlot, `"$var"`))
}

// dynamicEndpoint handles an endpoint that is not written out: a read
// passes (H5), a write only with a whole "$N" in a numeric slot (H6).
func (c *checker) dynamicEndpoint(ep field, verb string, fields []field) {
	if verb == "GET" || verb == "HEAD" {
		for _, f := range fields {
			key := f.val
			if f.dyn {
				key = f.prefix
			}
			if strings.HasPrefix(key, "query=") {
				c.deny("W3", "a gh api endpoint carrying a query is not written out, so it could be graphql", apiForm)
				return
			}
		}
		return
	}
	tmpl, ok := c.endpointTemplate(ep.word)
	if !ok {
		c.denyf("W3", apiForm, "the gh api write endpoint %s is not written out", ep.show())
		return
	}
	path, host := normalEndpoint(tmpl)
	if isGraphQL(path) {
		c.deny("W3", "the gh api graphql endpoint is not written out", apiForm)
		return
	}
	c.apiWrite(verb, path, host)
}

// endpointTemplate expands a write endpoint, replacing each whole
// double-quoted parameter ("$PR", "${ID}") with numSlot.
func (c *checker) endpointTemplate(w *syntax.Word) (string, bool) {
	cp := &syntax.Word{}
	for _, p := range w.Parts {
		if dq, ok := p.(*syntax.DblQuoted); ok && len(dq.Parts) == 1 {
			if pe, ok := dq.Parts[0].(*syntax.ParamExp); ok && pe.Param != nil && simpleParam(pe) {
				cp.Parts = append(cp.Parts, &syntax.SglQuoted{Value: numSlot})
				continue
			}
		}
		cp.Parts = append(cp.Parts, p)
	}
	vals, ok := c.staticFields(cp)
	if !ok || len(vals) != 1 {
		return "", false
	}
	return vals[0], true
}

func simpleParam(pe *syntax.ParamExp) bool {
	return !pe.Excl && !pe.Length && !pe.Width && pe.Index == nil && pe.Slice == nil && pe.Repl == nil && pe.Exp == nil && validName(pe.Param.Value)
}

// graphql is H7. Phase A denies every mutation.
func (c *checker) graphql(fields []field, inputs int) {
	const form = "a graphql query with no mutation, given as one -f query='...'"
	if inputs > 0 {
		c.deny("H7", "gh api graphql --input sends a query the guard cannot read", form)
		return
	}
	var queries []field
	for _, f := range fields {
		key := f.val
		if f.dyn {
			key = f.prefix
		}
		if strings.HasPrefix(key, "query=") || (f.dyn && strings.HasPrefix("query=", key)) {
			queries = append(queries, f)
		}
	}
	if len(queries) != 1 {
		c.deny("H7", "gh api graphql takes exactly one -f query=", form)
		return
	}
	q := queries[0]
	if q.dyn {
		c.deny("H7", "the graphql query is not written out", form)
		return
	}
	text := strings.TrimPrefix(q.val, "query=")
	if strings.HasPrefix(text, "@") {
		c.deny("H7", "the graphql query is read from a file", form)
		return
	}
	if mutationRE.MatchString(text) {
		c.deny("H7", "graphql mutations are Sev's; resolving review threads waits for the mutation allowlist", form)
	}
}
