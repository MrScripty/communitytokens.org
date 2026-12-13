package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// field is one argument as bash would pass it (W2). A dynamic field needs
// state the guard does not have (a variable, a substitution, a glob); it
// keeps the static text it starts and ends with, and whether bash could
// split it into several arguments.
type field struct {
	val    string
	dyn    bool
	prefix string
	suffix string
	split  bool
	word   *syntax.Word
}

// show returns the field as the agent wrote it, for messages.
func (f field) show() string {
	if !f.dyn {
		return f.val
	}
	return wordSource(f.word)
}

func wordSource(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b bytes.Buffer
	if err := syntax.NewPrinter().Print(&b, w); err != nil {
		return "?"
	}
	return b.String()
}

var errDynamic = errors.New("dynamic")

// recEnv answers IFS, PWD and HOME and records every other lookup. expand
// reads IFS and PWD before every word, so a $IFS or $PWD the guard cannot
// answer is caught in the word itself, by unresolved; HOME counts as a
// lookup once the input reassigns it.
type recEnv struct {
	c   *checker
	rec *bool
}

func (e recEnv) Get(name string) expand.Variable {
	switch name {
	case "IFS":
		return expand.Variable{}
	case "PWD":
		if e.c.st.dirOK && !e.c.changed["PWD"] {
			return expand.Variable{Set: true, Kind: expand.String, Str: e.c.st.dir}
		}
		return expand.Variable{}
	case "HOME":
		if e.c.changed["HOME"] {
			*e.rec = true
			return expand.Variable{}
		}
		return expand.Variable{Set: true, Kind: expand.String, Str: e.c.env.home}
	default:
		*e.rec = true
		return expand.Variable{}
	}
}

// trackedVars are the variables the guard answers itself (W2). An input that
// assigns one anywhere makes the guard's answer unknown for the whole input.
var trackedVars = set("IFS", "HOME", "PWD")

// noteSet records an assignment to name.
func (c *checker) noteSet(name string) {
	if trackedVars[name] {
		c.changed[name] = true
	}
}

// noteSetUnknown records an assignment to a name that is not written out,
// which may be any tracked variable.
func (c *checker) noteSetUnknown() {
	for name := range trackedVars {
		c.changed[name] = true
	}
}

// scanSets notes every assignment in a parsed input before it is walked:
// NAME=, declarations, for loops, ${NAME:=...}, arithmetic assignments,
// indirect arithmetic expressions (which bash evaluates recursively, so a
// variable can assign IFS), arithmetic [[ tests and declare -i. The builtins
// that set a variable they name (read, printf -v and the like) are noted
// where they run, by builtinSets.
func (c *checker) scanSets(n syntax.Node) {
	syntax.Walk(n, func(m syntax.Node) bool {
		switch m := m.(type) {
		case *syntax.Assign:
			if m.Name != nil {
				c.noteSet(m.Name.Value)
			}
		case *syntax.WordIter:
			if m.Name != nil {
				c.noteSet(m.Name.Value)
			}
		case *syntax.ParamExp:
			if m.Param != nil && m.Exp != nil && (m.Exp.Op == syntax.AssignUnset || m.Exp.Op == syntax.AssignUnsetOrNull) {
				c.noteSet(m.Param.Value)
			}
		case *syntax.BinaryArithm:
			if w, ok := m.X.(*syntax.Word); ok && arithAssign(m.Op) {
				c.noteSet(w.Lit())
			}
		case *syntax.UnaryArithm:
			if w, ok := m.X.(*syntax.Word); ok && (m.Op == syntax.Inc || m.Op == syntax.Dec) {
				c.noteSet(w.Lit())
			}
		case *syntax.ArithmExp:
			if arithmHasVar(m.X) {
				c.noteSetUnknown()
			}
		case *syntax.ArithmCmd:
			if arithmHasVar(m.X) {
				c.noteSetUnknown()
			}
		case *syntax.LetClause:
			for _, ex := range m.Exprs {
				if arithmHasVar(ex) {
					c.noteSetUnknown()
				}
			}
		case *syntax.BinaryTest:
			if isArithTestOp(m.Op) {
				if !isPureIntTest(m.X) || !isPureIntTest(m.Y) {
					c.noteSetUnknown()
				}
			}
		case *syntax.DeclClause:
			for _, as := range m.Args {
				if as.Naked && as.Value != nil {
					if lit := as.Value.Lit(); isIntFlag(lit) {
						c.noteSetUnknown()
					}
				}
			}
		default:
		}
		return true
	})
}

// isPureInt reports a decimal integer literal with no variable or expression.
func isPureInt(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
		if s == "" {
			return false
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// arithmHasVar reports whether an arithmetic expression references any
// variable or non-numeric word, which bash evaluates recursively as
// arithmetic and can therefore assign IFS.
func arithmHasVar(ex syntax.ArithmExpr) bool {
	if ex == nil {
		return false
	}
	found := false
	syntax.Walk(ex, func(n syntax.Node) bool {
		if found {
			return false
		}
		if w, ok := n.(*syntax.Word); ok {
			if !isPureInt(w.Lit()) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isArithTestOp(op syntax.BinTestOperator) bool {
	//nolint:exhaustive // every other test operator compares strings or files, not arithmetic
	switch op {
	case syntax.TsEql, syntax.TsNeq, syntax.TsLss, syntax.TsLeq, syntax.TsGtr, syntax.TsGeq:
		return true
	default:
		return false
	}
}

func isPureIntTest(te syntax.TestExpr) bool {
	w, ok := te.(*syntax.Word)
	return ok && isPureInt(w.Lit())
}

// isIntFlag reports a declaration option cluster that enables the -i integer
// attribute, such as -i, -xi or -ir.
func isIntFlag(s string) bool {
	return strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.Contains(s[1:], "i")
}

// arithAssign reports an arithmetic operator that assigns its left side.
func arithAssign(op syntax.BinAritOperator) bool {
	//nolint:exhaustive // the default clause answers every other operator, and any a later parser adds, as no assignment
	switch op {
	case syntax.Assgn, syntax.AddAssgn, syntax.SubAssgn, syntax.MulAssgn, syntax.QuoAssgn, syntax.RemAssgn,
		syntax.AndAssgn, syntax.OrAssgn, syntax.XorAssgn, syntax.ShlAssgn, syntax.ShrAssgn, syntax.AndBoolAssgn,
		syntax.OrBoolAssgn, syntax.XorBoolAssgn, syntax.PowAssgn:
		return true
	default:
		return false
	}
}

// builtinSets notes the variables a builtin sets by name: read, getopts,
// mapfile, readarray, unset, let and wait -p take them as operands, printf
// after -v. A name that is not written out may be any tracked variable. A
// prompt variable set this way holds text the guard has not seen, so it
// denies (E2), but for unset and let, which leave no text.
func (c *checker) builtinSets(base string, args []field) {
	note := func(name string) {
		c.noteSet(name)
		if name == "GLOBIGNORE" && base != "unset" {
			c.deny("E1", "GLOBIGNORE changes glob matching so patterns can match hidden files", "")
		}
		if promptVars[name] && base != "unset" && base != "let" {
			c.denyf("E2", "", "%s is set by %s to text the guard has not seen, and bash expands it, substitutions included, each time it prints it", name, base)
		}
	}
	switch base {
	case "let":
		for _, a := range args {
			if a.dyn {
				c.noteSetUnknown()
				continue
			}
			if !isPureInt(a.val) {
				c.noteSetUnknown()
			}
			if ifsArithAssignRE.MatchString(a.val) {
				c.deny("E1", "assigning IFS in arithmetic changes word splitting for later commands", "")
			}
			name, _, _ := strings.Cut(a.val, "=")
			note(strings.TrimSpace(name))
		}
	case "read", "getopts", "mapfile", "readarray", "unset", "wait":
		for _, a := range args {
			if a.dyn {
				c.noteSetUnknown()
				continue
			}
			name, _, _ := strings.Cut(a.val, "=")
			note(strings.TrimSpace(name))
		}
	case "printf":
		for i, a := range args {
			switch {
			case a.dyn:
			case a.val == "-v" && i+1 < len(args):
				if args[i+1].dyn {
					c.noteSetUnknown()
				} else {
					note(args[i+1].val)
				}
			case strings.HasPrefix(a.val, "-v"):
				note(a.val[2:])
			default:
			}
		}
	default:
	}
}

// unresolved reports a word whose value the guard would get wrong: any
// $IFS, since bash splits on its value and expand reads it as unset; $PWD
// when the directory is unknown or PWD was reassigned; and, when splits is
// set, any unquoted expansion after IFS was reassigned, since the split is
// then unknown. A reassigned HOME is caught by recEnv.
func (c *checker) unresolved(n syntax.Node, splits bool) bool {
	if usesParam(n, "IFS") {
		return true
	}
	if (!c.st.dirOK || c.changed["PWD"]) && usesParam(n, "PWD") {
		return true
	}
	if w, ok := n.(*syntax.Word); ok && splits && c.changed["IFS"] {
		for _, p := range w.Parts {
			switch p.(type) {
			case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ArithmExp, *syntax.ProcSubst:
				return true
			default:
			}
		}
	}
	return false
}

func (e recEnv) Each(func(string, expand.Variable) bool) {}

func (c *checker) config(rec *bool) *expand.Config {
	return &expand.Config{
		Env: recEnv{c: c, rec: rec},
		CmdSubst: func(w io.Writer, cs *syntax.CmdSubst) error {
			if body, ok := catHeredoc(cs); ok {
				_, err := io.WriteString(w, body)
				return err
			}
			*rec = true
			return errDynamic
		},
		ProcSubst: func(*syntax.ProcSubst) (string, error) {
			*rec = true
			return "", errDynamic
		},
		ReadDir2: func(string) ([]fs.DirEntry, error) {
			*rec = true
			return nil, errDynamic
		},
	}
}

// staticFields expands w as a command argument. ok is false when the word
// needs runtime state.
func (c *checker) staticFields(w *syntax.Word) (out []string, ok bool) {
	if c.unresolved(w, true) {
		return nil, false
	}
	cp := *w
	cp.Parts = append([]syntax.WordPart(nil), w.Parts...)
	words := []*syntax.Word{&cp}
	if syntax.SplitBraces(&cp) {
		words = nil
		for bw, err := range expand.BracesSeq(nil, &cp) {
			if err != nil {
				return nil, false
			}
			// bash drops a word that brace expansion left empty and unquoted.
			if emptyWord(bw) {
				continue
			}
			words = append(words, bw)
		}
	}
	for _, x := range words {
		rec := false
		fs, err := expand.Fields(c.config(&rec), x)
		if err != nil || rec {
			return nil, false
		}
		out = append(out, fs...)
	}
	return out, true
}

func emptyWord(w *syntax.Word) bool {
	for _, p := range w.Parts {
		lit, ok := p.(*syntax.Lit)
		if !ok || lit.Value != "" {
			return false
		}
	}
	return true
}

// usesParam reports whether n expands the parameter name anywhere.
func usesParam(n syntax.Node, name string) bool {
	found := false
	syntax.Walk(n, func(m syntax.Node) bool {
		if pe, ok := m.(*syntax.ParamExp); ok && pe.Param != nil && pe.Param.Value == name {
			found = true
		}
		return !found
	})
	return found
}

// fieldsOf evaluates command words into fields.
func (c *checker) fieldsOf(words []*syntax.Word) []field {
	var out []field
	for _, w := range words {
		if vals, ok := c.staticFields(w); ok {
			for _, v := range vals {
				out = append(out, field{val: v, word: w})
			}
			continue
		}
		out = append(out, c.dynamicField(w))
	}
	return out
}

func (c *checker) dynamicField(w *syntax.Word) field {
	f := field{dyn: true, word: w}
	cp := *w
	cp.Parts = append([]syntax.WordPart(nil), w.Parts...)
	if syntax.SplitBraces(&cp) {
		for _, p := range cp.Parts {
			if _, ok := p.(*syntax.BraceExp); ok {
				// One word may become several; nothing about it is fixed.
				f.split = true
				return f
			}
		}
	}
	parts := w.Parts
	var pre strings.Builder
	for i, p := range parts {
		text, whole := c.partText(p, i == 0, false, true)
		pre.WriteString(text)
		if !whole {
			break
		}
	}
	f.prefix = pre.String()
	var suf []string
	for i := len(parts) - 1; i >= 0; i-- {
		text, whole := c.partText(parts[i], i == 0, false, false)
		suf = append(suf, text)
		if !whole {
			break
		}
	}
	for i := len(suf) - 1; i >= 0; i-- {
		f.suffix += suf[i]
	}
	for _, p := range parts {
		if dq, ok := p.(*syntax.DblQuoted); ok {
			if multiWord(dq) {
				f.split = true
			}
			continue
		}
		if _, whole := c.partText(p, false, false, true); !whole {
			f.split = true
		}
	}
	return f
}

// multiWord reports an expansion that gives several words even inside
// double quotes: "$@", "${@:2}", "${a[@]}", "${!a[@]}", "${!prefix@}" and
// their forms with an operator. Command substitutions inside are one word.
func multiWord(dq *syntax.DblQuoted) bool {
	found := false
	syntax.Walk(dq, func(n syntax.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.ArithmExp:
			return false
		case *syntax.ParamExp:
			if arrayWords(n) {
				found = true
				return false
			}
		default:
		}
		return true
	})
	return found
}

func arrayWords(pe *syntax.ParamExp) bool {
	if pe.Length {
		return false // ${#a[@]} counts
	}
	if pe.Names == syntax.NamesPrefixWords {
		return true
	}
	if pe.Excl && pe.Index == nil && pe.Names == 0 {
		return true // ${!name}: name may hold @ or arr[@]
	}
	if pe.Param != nil && pe.Param.Value == "@" {
		return true
	}
	if w, ok := pe.Index.(*syntax.Word); ok && w.Lit() == "@" {
		return true
	}
	return false
}

// partText returns the static text of one word part: all of it when whole,
// else the part before (fromStart) or after (!fromStart) the first dynamic
// piece.
func (c *checker) partText(p syntax.WordPart, first, quoted, fromStart bool) (string, bool) {
	switch p := p.(type) {
	case *syntax.DblQuoted:
		if p.Dollar {
			return "", false
		}
		var texts []string
		inner := p.Parts
		whole := true
		if fromStart {
			for _, q := range inner {
				t, w := c.partText(q, false, true, true)
				texts = append(texts, t)
				if !w {
					whole = false
					break
				}
			}
			return strings.Join(texts, ""), whole
		}
		for i := len(inner) - 1; i >= 0; i-- {
			t, w := c.partText(inner[i], false, true, false)
			texts = append([]string{t}, texts...)
			if !w {
				whole = false
				break
			}
		}
		return strings.Join(texts, ""), whole
	case *syntax.Lit:
		if !quoted {
			if i := globIndex(p.Value); i >= 0 {
				if fromStart {
					return unescape(p.Value[:i], false), false
				}
				return unescape(p.Value[strings.LastIndexAny(p.Value, "*?[")+1:], false), false
			}
		}
		if first && !quoted && strings.HasPrefix(p.Value, "~") {
			v := p.Value
			if (v == "~" || strings.HasPrefix(v, "~/")) && !c.changed["HOME"] {
				return c.env.home + unescape(v[1:], false), true
			}
			// ~user, or ~ after HOME was reassigned: unknown home, then
			// the static rest of the path.
			if i := strings.Index(v, "/"); i >= 0 && !fromStart {
				return unescape(v[i:], false), false
			}
			return "", false
		}
		return unescape(p.Value, quoted), true
	default:
		w := &syntax.Word{Parts: []syntax.WordPart{p}}
		if quoted {
			w = &syntax.Word{Parts: []syntax.WordPart{&syntax.DblQuoted{Parts: []syntax.WordPart{p}}}}
		}
		if vals, ok := c.staticFields(w); ok {
			return strings.Join(vals, " "), true
		}
		return "", false
	}
}

// splitForm is the allowed form for a value that can split. Double quotes keep
// one word together, except "$@" and "${a[@]}", which split inside them too:
// for those the form is one variable.
func splitForm(f field) string {
	if quotedArray(f.word) {
		return `a single variable in double quotes, as in "$msg", or the text written out`
	}
	return "the value in double quotes"
}

// quotedArray reports whether w holds "$@" or "${a[@]}" inside double quotes.
func quotedArray(w *syntax.Word) bool {
	if w == nil {
		return false
	}
	found := false
	syntax.Walk(w, func(n syntax.Node) bool {
		dq, ok := n.(*syntax.DblQuoted)
		if !ok {
			return !found
		}
		for _, p := range dq.Parts {
			pe, ok := p.(*syntax.ParamExp)
			if !ok {
				continue
			}
			if pe.Param != nil && pe.Param.Value == "@" {
				found = true
			}
			if idx, ok := pe.Index.(*syntax.Word); ok && len(idx.Parts) == 1 {
				if lit, ok := idx.Parts[0].(*syntax.Lit); ok && lit.Value == "@" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// globbedLiteral returns the text of a word written out but for an unquoted
// glob character, such as an endpoint with ?query, and whether w is one. The
// text in single quotes is the word written out.
func globbedLiteral(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	glob := false
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			if globIndex(p.Value) >= 0 {
				glob = true
			}
			b.WriteString(unescape(p.Value, false))
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		default:
			return "", false
		}
	}
	return b.String(), glob && !strings.Contains(b.String(), "'")
}

// globIndex finds the first unescaped glob character in an unquoted literal.
func globIndex(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '*', '?', '[':
			return i
		default:
		}
	}
	return -1
}

// unescape removes bash's backslash quoting from literal text.
func unescape(s string, quoted bool) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		next := s[i+1]
		if quoted && !strings.ContainsRune("$`\"\\\n", rune(next)) {
			b.WriteByte('\\')
			continue
		}
		i++
		if next != '\n' {
			b.WriteByte(next)
		}
	}
	return b.String()
}

// literal expands an assignment value or a here-string: no splitting, no
// globbing, no brace expansion.
func (c *checker) literal(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", true
	}
	if c.unresolved(w, false) {
		return "", false
	}
	cp := &syntax.Word{}
	for _, p := range w.Parts {
		if lit, ok := p.(*syntax.Lit); ok {
			p = &syntax.Lit{ValuePos: lit.ValuePos, ValueEnd: lit.ValueEnd, Value: unescape(lit.Value, false)}
		}
		cp.Parts = append(cp.Parts, p)
	}
	rec := false
	s, err := expand.Literal(c.config(&rec), cp)
	if err != nil || rec {
		return "", false
	}
	return s, true
}

// heredocQuoted reports whether a here-document's delimiter is quoted, which
// makes its body plain text.
func heredocQuoted(delim *syntax.Word) bool {
	if delim == nil {
		return false
	}
	for _, p := range delim.Parts {
		switch p := p.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			return true
		case *syntax.Lit:
			if strings.Contains(p.Value, `\`) {
				return true
			}
		default:
		}
	}
	return false
}

// heredocText returns the body of a quoted here-document.
func heredocText(r *syntax.Redirect) (string, bool) {
	if r.Hdoc == nil {
		return "", true
	}
	var b strings.Builder
	for _, p := range r.Hdoc.Parts {
		lit, ok := p.(*syntax.Lit)
		if !ok {
			return "", false
		}
		b.WriteString(lit.Value)
	}
	text := b.String()
	if r.Op == syntax.DashHdoc {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			lines[i] = strings.TrimLeft(l, "\t")
		}
		text = strings.Join(lines, "\n")
	}
	return text, true
}

// stdinText returns what a here-document or here-string feeds a command,
// when it is static.
func (c *checker) stdinText(r *syntax.Redirect) (string, bool) {
	//nolint:exhaustive // the default clause answers every other operator, and any a later parser adds, as not static
	switch r.Op {
	case syntax.Hdoc, syntax.DashHdoc:
		if heredocQuoted(r.Word) {
			return heredocText(r)
		}
		if r.Hdoc == nil {
			return "", true
		}
		if c.unresolved(r.Hdoc, false) {
			return "", false
		}
		rec := false
		s, err := expand.Document(c.config(&rec), r.Hdoc)
		if err != nil || rec {
			return "", false
		}
		return s, true
	case syntax.WordHdoc:
		s, ok := c.literal(r.Word)
		return s + "\n", ok
	default:
		return "", false
	}
}

// catHeredoc recognises `$(cat <<'X' ... X)`, whose output is the body.
func catHeredoc(cs *syntax.CmdSubst) (string, bool) {
	if len(cs.Stmts) != 1 {
		return "", false
	}
	s := cs.Stmts[0]
	call, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || s.Negated || s.Background || s.Coprocess || len(call.Assigns) > 0 || len(call.Args) != 1 || len(s.Redirs) != 1 {
		return "", false
	}
	if lit := call.Args[0].Lit(); lit != "cat" {
		return "", false
	}
	r := s.Redirs[0]
	if (r.Op != syntax.Hdoc && r.Op != syntax.DashHdoc) || (r.N != nil && r.N.Value != "0") || !heredocQuoted(r.Word) {
		return "", false
	}
	return heredocText(r)
}
