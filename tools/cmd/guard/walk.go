package main

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxDepth bounds re-parsing: -c strings, eval, trap, alias, watch, rebase
// -x, here-documents fed to a shell and command-valued variables (W1).
const maxDepth = 6

// r0 ends every denial (R0).
const r0 = "If no allowed form fits the task, stop and ask Sev; do not try another spelling, wrapper or tool."

// env is what the guard reads from outside the command: repository state,
// the file system and the home directory. Tests replace all three.
type env struct {
	repo repoReader
	stat func(string) (fs.FileInfo, error)
	home string
}

type denial struct{ rule, reason string }

// curEntry is a branch set or moved by an earlier command in the input.
type curEntry struct {
	name  string
	known bool
}

// state follows the shell along the input (G8): the directory and, per
// repository, the branch changes made so far.
type state struct {
	dir     string
	dirOK   bool
	cur     map[string]curEntry
	curLost bool
}

func (s state) clone() state {
	out := s
	out.cur = make(map[string]curEntry, len(s.cur))
	for k, v := range s.cur {
		out.cur[k] = v
	}
	return out
}

// gateWrite is a write to a path by an earlier command (GATE_WRITERS and the
// git commands that write the work tree). tree covers everything under
// path; glob marks a pathspec pattern; unresolved is a write the guard
// cannot place.
type gateWrite struct {
	path       string
	tree       bool
	glob       bool
	unresolved bool
}

type checker struct {
	env     *env
	st      state
	depth   int
	fnDepth int
	writes  []gateWrite
	err     *denial
	// changed holds the trackedVars the input assigns anywhere (W2).
	changed map[string]bool
	// raw is the whole input, which every re-parsed string comes from.
	raw string
}

// decide returns the denial for command, or nil when it may run. An input
// that assigns IFS, HOME or PWD is read a second time with them unknown from
// the start, since code read before the assignment (a function body, a trap,
// an eval) may run after it.
func decide(command, cwd string, e *env) *denial {
	c := newChecker(cwd, e, nil)
	c.raw = command
	c.parse(command)
	if c.err != nil || len(c.changed) == 0 {
		return c.err
	}
	again := newChecker(cwd, e, c.changed)
	again.raw = command
	again.parse(command)
	return again.err
}

func newChecker(cwd string, e *env, changed map[string]bool) *checker {
	c := &checker{env: e, st: state{dir: filepath.Clean(cwd), dirOK: cwd != "", cur: map[string]curEntry{}}, changed: map[string]bool{}}
	for k := range changed {
		c.changed[k] = true
	}
	return c
}

// deny records the first denial: rule ID, what was refused, the allowed
// form when there is one, then the R0 sentence.
func (c *checker) deny(rule, what, allowed string) {
	if c.err != nil {
		return
	}
	var b strings.Builder
	b.WriteString(rule)
	b.WriteString(": ")
	b.WriteString(strings.TrimSuffix(what, "."))
	b.WriteString(".")
	if allowed != "" {
		b.WriteString(" Allowed form: ")
		b.WriteString(strings.TrimSuffix(allowed, "."))
		b.WriteString(".")
	}
	b.WriteString(" ")
	b.WriteString(r0)
	c.err = &denial{rule: rule, reason: b.String()}
}

func (c *checker) denyf(rule, allowed, format string, a ...any) {
	c.deny(rule, fmt.Sprintf(format, a...), allowed)
}

// parse checks src as bash at one more level of nesting.
func (c *checker) parse(src string) {
	if c.err != nil {
		return
	}
	if c.depth >= maxDepth {
		c.deny("W1", "commands re-parsed through -c, eval, trap and the like nest more than 6 deep", "the inner command run directly")
		return
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		c.denyf("W1", "", "the command could not be parsed as bash (%v)", err)
		return
	}
	c.scanSets(file)
	c.depth++
	c.stmts(file.Stmts)
	c.depth--
}

// --- state ---------------------------------------------------------------

// conditional runs f where it may not run (right of ||, if, case, loops):
// what f changes is unknown afterwards.
func (c *checker) conditional(f func()) {
	before := c.st.clone()
	f()
	after := c.st
	c.st = before
	if after.dir != before.dir || after.dirOK != before.dirOK {
		c.st.dirOK = false
	}
	c.loseChangedBranches(before, after)
}

// subshell runs f in a child shell: the directory comes back, while branch
// changes, which live in the repository, stay as unknowns.
func (c *checker) subshell(f func()) {
	before := c.st.clone()
	f()
	after := c.st
	c.st = before
	c.loseChangedBranches(before, after)
}

func (c *checker) loseChangedBranches(before, after state) {
	if after.curLost {
		c.st.curLost = true
	}
	for k, e := range after.cur {
		if b, ok := before.cur[k]; !ok || b != e {
			c.st.cur[k] = curEntry{}
		}
	}
}

// loop runs a loop body twice, the second time from what the first left.
func (c *checker) loop(f func()) {
	c.conditional(f)
	c.conditional(f)
}

// later runs f as code that runs at some later point (function bodies, trap
// actions, alias values): the branch is unknown there.
func (c *checker) later(f func()) {
	c.fnDepth++
	c.conditional(f)
	c.fnDepth--
}

// --- statements ------------------------------------------------------------

// stmts runs a list whose statements are joined by ; or newlines. The next
// statement runs whether or not the one before succeeded, so a branch a
// statement set is unknown after it (G8); only && carries it forward. The
// last statement's branch stays, since its status is the list's.
func (c *checker) stmts(list []*syntax.Stmt) {
	for i, s := range list {
		if c.err != nil {
			return
		}
		if i == len(list)-1 {
			c.stmt(s)
			return
		}
		before := c.st.clone()
		c.stmt(s)
		for k, e := range c.st.cur {
			if b, ok := before.cur[k]; e.known && (!ok || b != e) {
				c.st.cur[k] = curEntry{}
			}
		}
	}
}

func (c *checker) stmt(s *syntax.Stmt) {
	if s == nil || c.err != nil {
		return
	}
	if s.Background || s.Coprocess {
		c.subshell(func() { c.stmtBody(s) })
		return
	}
	c.stmtBody(s)
}

func (c *checker) stmtBody(s *syntax.Stmt) {
	if call, ok := s.Cmd.(*syntax.CallExpr); ok {
		c.callStmt(call, s.Redirs)
		return
	}
	nodes := make([]syntax.Node, 0, len(s.Redirs))
	for _, r := range s.Redirs {
		nodes = append(nodes, r)
	}
	c.substitutions(nodes...)
	c.redirectEffects(s.Redirs)
	switch cmd := s.Cmd.(type) {
	case nil:
	case *syntax.Block:
		c.stmts(cmd.Stmts)
	case *syntax.Subshell:
		c.subshell(func() { c.stmts(cmd.Stmts) })
	case *syntax.BinaryCmd:
		//nolint:exhaustive // the default clause is the pipeline case, and it takes any operator a later parser adds
		switch cmd.Op {
		case syntax.AndStmt:
			c.stmt(cmd.X)
			c.stmt(cmd.Y)
		case syntax.OrStmt:
			c.conditional(func() { c.stmt(cmd.X) })
			c.conditional(func() { c.stmt(cmd.Y) })
		default: // pipelines: every part runs in a child shell
			c.subshell(func() { c.stmt(cmd.X) })
			c.subshell(func() { c.stmt(cmd.Y) })
		}
	case *syntax.IfClause:
		c.conditional(func() { c.ifClause(cmd) })
	case *syntax.WhileClause:
		c.loop(func() {
			c.stmts(cmd.Cond)
			c.stmts(cmd.Do)
		})
	case *syntax.ForClause:
		c.substitutions(cmd.Loop)
		c.loop(func() { c.stmts(cmd.Do) })
	case *syntax.CaseClause:
		c.substitutions(cmd.Word)
		for _, item := range cmd.Items {
			for _, p := range item.Patterns {
				c.substitutions(p)
			}
			c.conditional(func() { c.stmts(item.Stmts) })
		}
	case *syntax.FuncDecl:
		c.later(func() { c.stmt(cmd.Body) })
	case *syntax.ArithmCmd:
		c.substitutions(cmd)
	case *syntax.TestClause:
		c.substitutions(cmd)
		c.testClause(cmd)
	case *syntax.LetClause:
		c.substitutions(cmd)
		c.letClause(cmd)
	case *syntax.DeclClause:
		c.declClause(cmd)
	case *syntax.TimeClause:
		c.stmt(cmd.Stmt)
	case *syntax.CoprocClause:
		c.subshell(func() { c.stmt(cmd.Stmt) })
	default:
		c.denyf("W1", "", "the guard does not read %T commands", cmd)
	}
}

func (c *checker) ifClause(ic *syntax.IfClause) {
	for ic != nil && c.err == nil {
		c.stmts(ic.Cond)
		c.stmts(ic.Then)
		ic = ic.Else
	}
}

// substitutions checks the commands inside $(...), `...` and <(...) in the
// given nodes. Each runs in a child shell.
func (c *checker) substitutions(nodes ...syntax.Node) {
	for _, n := range nodes {
		if n == nil || c.err != nil {
			continue
		}
		syntax.Walk(n, func(m syntax.Node) bool {
			if c.err != nil {
				return false
			}
			switch m := m.(type) {
			case *syntax.CmdSubst:
				c.subshell(func() { c.stmts(m.Stmts) })
				return false
			case *syntax.ProcSubst:
				c.subshell(func() { c.stmts(m.Stmts) })
				return false
			default:
				return true
			}
		})
	}
}

// callStmt checks a simple command. Its substitutions run first, so their
// effects come first; their denials rank below the command's own, which
// names the rule the agent's spelling hit.
func (c *checker) callStmt(call *syntax.CallExpr, redirs []*syntax.Redirect) {
	var nodes []syntax.Node
	for _, r := range redirs {
		nodes = append(nodes, r)
	}
	for _, a := range call.Assigns {
		nodes = append(nodes, a)
	}
	for _, w := range call.Args {
		nodes = append(nodes, w)
	}
	c.substitutions(nodes...)
	inner := c.err
	c.err = nil
	c.redirectEffects(redirs)
	for _, as := range call.Assigns {
		c.assign(as)
	}
	if len(call.Args) > 0 {
		c.exec(c.fieldsOf(call.Args), redirs)
	}
	if c.err == nil {
		c.err = inner
	}
}

// --- redirections ------------------------------------------------------------

func isOutput(op syntax.RedirOperator) bool {
	//nolint:exhaustive // every other operator, and any a later parser adds, is not an output
	switch op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrInOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll,
		syntax.RdrAllClob, syntax.AppAllClob:
		return true
	default:
		return false
	}
}

func (c *checker) redirectEffects(redirs []*syntax.Redirect) {
	for _, r := range redirs {
		if c.err != nil {
			return
		}
		if r.Word == nil {
			continue
		}
		switch {
		case isOutput(r.Op) || r.Op == syntax.DplOut:
			fs := c.fieldsOf([]*syntax.Word{r.Word})
			for _, f := range fs {
				if r.Op == syntax.DplOut && !f.dyn && isFD(f.val) {
					continue
				}
				c.guardWrite(f, false)
				c.recordWrite(f, false)
				c.secretPath(f)
			}
		case r.Op == syntax.RdrIn:
			for _, f := range c.fieldsOf([]*syntax.Word{r.Word}) {
				c.secretReadFile(f, false)
			}
		case r.Op == syntax.WordHdoc || r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc:
			if text, ok := c.stdinText(r); ok {
				c.inertText(text) // read x <<< 'a[$(cmd)]' stores it
			}
		default:
		}
	}
}

var fdRE = regexp.MustCompile(`^([0-9]+-?|-)$`)

func isFD(s string) bool { return fdRE.MatchString(s) }

// stdinRedirect returns the last redirection of standard input.
func stdinRedirect(redirs []*syntax.Redirect) *syntax.Redirect {
	var last *syntax.Redirect
	for _, r := range redirs {
		if r.N != nil && r.N.Value != "0" {
			continue
		}
		//nolint:exhaustive // every other operator, and any a later parser adds, feeds no stdin
		switch r.Op {
		case syntax.RdrIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.RdrInOut, syntax.DplIn:
			last = r
		default:
		}
	}
	return last
}

// --- assignments (E1, E2) ----------------------------------------------------

// declClause is E1 for export, declare, typeset, readonly and local written
// as themselves; declArgs covers them reached through builtin, command or
// quoting.
func (c *checker) declClause(d *syntax.DeclClause) {
	c.substitutions(d)
	nameref := false
	integer := false
	for _, as := range d.Args {
		if c.err != nil {
			return
		}
		switch {
		case !as.Naked:
			if integer && as.Name != nil {
				if as.Name.Value == "IFS" {
					c.deny("E1", "declaring IFS with -i evaluates assignments as arithmetic and changes word splitting", "")
					return
				}
				if val, ok := c.literal(as.Value); ok && ifsArithAssignRE.MatchString(val) {
					c.deny("E1", "assigning IFS in an integer declaration changes word splitting for later commands", "")
					return
				}
			}
			if nameref && as.Name != nil {
				target, ok := c.literal(as.Value)
				c.namerefTarget(as.Name.Value, target, ok)
			}
			c.assign(as)
		case as.Name != nil:
			c.declField(field{val: as.Name.Value}, &nameref, &integer)
		case as.Value != nil:
			for _, f := range c.fieldsOf([]*syntax.Word{as.Value}) {
				c.declField(f, &nameref, &integer)
				if c.err != nil {
					return
				}
			}
		default:
		}
	}
}

func (c *checker) declArgs(args []field) {
	nameref := false
	integer := false
	for _, f := range args {
		c.declField(f, &nameref, &integer)
		if c.err != nil {
			return
		}
	}
}

// declField applies E1 to one argument of a declaration builtin. A name
// with no value exports or keeps a value the guard has not seen (one set by
// printf -v, read or ${NAME:=...}), so it is checked as not written out;
// NAME+=value is too, since the result holds the old value.
func (c *checker) declField(f field, nameref, integer *bool) {
	const what = "a declare, export, local or readonly argument is not written out, so the variable it sets cannot be checked"
	if f.dyn {
		name, _, hasEq := strings.Cut(f.prefix, "=")
		name = strings.TrimSuffix(name, "+")
		if !hasEq || !validName(name) || f.split || *nameref {
			c.deny("E1", what, "the assignment written out")
			return
		}
		c.checkEnv(name, "", false)
		return
	}
	v := f.val
	if strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+") {
		if strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "--") {
			if strings.Contains(v, "n") {
				*nameref = true // declare -n: a name for another variable
			}
			if strings.Contains(v, "i") {
				*integer = true
				c.noteSetUnknown()
			}
		}
		return
	}
	name, val, hasEq := strings.Cut(v, "=")
	appendOp := strings.HasSuffix(name, "+")
	name = strings.TrimSuffix(name, "+")
	if i := strings.IndexByte(name, '['); i > 0 {
		c.noteSet(name[:i]) // IFS[0]=x sets IFS
		if guardedVar(name[:i]) {
			c.denyf("E1", "", "%s is set as an array", name[:i])
		}
		return
	}
	if !validName(name) {
		return
	}
	if *integer {
		if name == "IFS" {
			c.deny("E1", "declaring IFS with -i evaluates assignments as arithmetic and changes word splitting", "")
			return
		}
		if hasEq && ifsArithAssignRE.MatchString(val) {
			c.deny("E1", "assigning IFS in an integer declaration changes word splitting for later commands", "")
			return
		}
	}
	if *nameref && hasEq {
		c.namerefTarget(name, val, true)
	}
	if !hasEq || appendOp {
		c.checkEnv(name, "", false)
		return
	}
	c.checkEnv(name, val, true)
}

// namerefTarget is E1 for declare -n NAME=TARGET: assigning NAME sets
// TARGET, so a guarded or unknown target denies.
func (c *checker) namerefTarget(name, target string, static bool) {
	c.noteSet(target)
	if !static || guardedVar(target) {
		c.denyf("E1", "the assignment written out", "%s is a name for %s, which the guard checks only where it is assigned by name", name, target)
	}
}

func (c *checker) assign(as *syntax.Assign) {
	if as.Name == nil || c.err != nil {
		return
	}
	name := as.Name.Value
	if as.Array != nil || as.Index != nil {
		if guardedVar(name) {
			c.denyf("E1", "", "%s is set as an array", name)
		}
		return
	}
	if as.Append {
		c.checkEnv(name, "", false) // the result holds the old value
		return
	}
	val, ok := c.literal(as.Value)
	if !ok && mentionsSecret(wordSource(as.Value)) {
		c.deny("C9", "the release key and ~/.communitytokens are Sev's to read", "")
		return
	}
	c.checkEnv(name, val, ok)
}

var nameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validName(s string) bool { return nameRE.MatchString(s) }

func guardedVar(name string) bool {
	return strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "GH_") || name == "GITHUB_TOKEN" ||
		name == "BASH_ENV" || name == "ENV" || name == "GLOBIGNORE" || cmdVars[name] || promptVars[name]
}

// checkEnv applies E1 and E2 to NAME=VALUE; static is false when the value
// is not written out.
func (c *checker) checkEnv(name, val string, static bool) {
	c.noteSet(name)
	if static {
		// d=~/.communitytokens; cat "$d/config.json" reads it through d.
		c.secretPath(field{val: val})
		if c.err == nil {
			c.inertText(val)
		}
		if c.err != nil {
			return
		}
	}
	if promptVars[name] {
		if !static {
			c.denyf("E2", "", "%s is set to text that is not written out, and bash expands it, substitutions included, each time it prints it", name)
			return
		}
		c.expandedText(val)
		if c.err != nil {
			return
		}
	}
	if cmdVars[name] {
		if !static {
			c.denyf("E2", "", "%s is set to a command that is not written out", name)
			return
		}
		for _, text := range commandTexts(name, val) {
			c.checkCommandText(text)
			if c.err != nil {
				return
			}
		}
	}
	switch {
	case strings.HasPrefix(name, "GIT_"):
		switch {
		case name == "GIT_CONFIG_GLOBAL":
			if !static || val != "/dev/null" {
				c.deny("E1", "GIT_CONFIG_GLOBAL may only be /dev/null", "GIT_CONFIG_GLOBAL=/dev/null")
			}
		case gitEnv[name] || strings.HasPrefix(name, "GIT_TRACE2"):
		default:
			c.denyf("E1", "", "%s is not on the guard's list of git variables; it can redirect git's config, hooks or repository", name)
		}
	case strings.HasPrefix(name, "GH_") || name == "GITHUB_TOKEN":
		if !ghEnv[name] {
			c.denyf("E1", "", "%s is not on the guard's list of gh variables", name)
		}
	case name == "BASH_ENV" || name == "ENV":
		if !static {
			c.denyf("E1", "", "%s names a startup file that is not written out", name)
			return
		}
		if bad := c.scriptPathProblem(val); bad != "" {
			c.denyf("E1", "", "%s %s", name, bad)
		}
	case name == "GLOBIGNORE":
		c.deny("E1", "GLOBIGNORE changes glob matching so patterns can match hidden files", "")
	default:
	}
}

var subscriptSubst = regexp.MustCompile("\\[[^\\]]*(\\$\\(|`)")

// inertText checks text that bash may later evaluate as arithmetic, where
// a subscript runs its substitutions: x='a[$(cmd)]'; echo $((x)) runs cmd,
// as do (( x )), let and a declare -i variable. Text holding a subscript
// with a substitution is checked as if expanded.
func (c *checker) inertText(s string) {
	if subscriptSubst.MatchString(s) {
		c.expandedText(s)
	}
}

// expandedText checks the substitutions bash runs when it expands s as it
// expands a double-quoted string (a prompt, or arithmetic over a variable's
// value), with and without the backslashes before $ and `, which prompt
// decoding may remove first.
func (c *checker) expandedText(s string) {
	if !strings.ContainsAny(s, "$`") {
		return
	}
	const delim = "GUARD_EXPANDED_TEXT_END"
	if strings.Contains(s, delim) {
		c.deny("W1", "the text holds the guard's own end marker", "")
		return
	}
	plain := strings.NewReplacer(`\$`, `$`, "\\`", "`").Replace(s)
	for _, text := range []string{s, plain} {
		c.checkCommandText(": <<" + delim + "\n" + text + "\n" + delim + "\n")
		if c.err != nil {
			return
		}
	}
}

// commandTexts returns the command lines a command-valued variable runs:
// the value with a file name appended, as an editor or pager gets it; for
// LESSOPEN and LESSCLOSE the value without its leading | or - and with %s
// filled in; for BROWSER the whole value, as gh reads it, and each entry of
// a colon-separated list that parses, as Python's webbrowser reads it.
func commandTexts(name, val string) []string {
	switch name {
	case "LESSOPEN", "LESSCLOSE":
		return []string{strings.ReplaceAll(strings.TrimLeft(val, "|-"), "%s", "x")}
	case "BROWSER":
		out := []string{strings.ReplaceAll(val, "%s", "x") + " x"}
		if entries := strings.Split(val, ":"); len(entries) > 1 {
			for _, entry := range entries {
				text := strings.ReplaceAll(entry, "%s", "x") + " x"
				if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), ""); err == nil {
					out = append(out, text)
				}
			}
		}
		return out
	default:
		return []string{val + " .git/COMMIT_EDITMSG"}
	}
}

// checkCommandText checks text that something else will run as a command
// line, in a child shell.
func (c *checker) checkCommandText(text string) {
	c.subshell(func() { c.parse(text) })
}

// --- commands -------------------------------------------------------------

// exec classifies one command's fields.
func (c *checker) exec(args []field, redirs []*syntax.Redirect) {
	if len(args) == 0 || c.err != nil {
		return
	}
	c.gateWords(args)
	for _, a := range args {
		if !a.dyn && c.err == nil {
			c.inertText(a.val) // read, printf -v and declare can store it
		}
	}
	if c.err != nil {
		return
	}
	base, ok := c.commandName(args[0])
	if !ok {
		return
	}
	rest := args[1:]
	c.builtinSets(base, rest)
	if c.err != nil {
		return
	}
	if base == "sign-release.sh" {
		c.deny("C9", "sign-release.sh is Sev's to run", "")
		return
	}
	switch {
	case base == "git":
		c.git(rest)
	case strings.HasPrefix(base, "git-"):
		c.gitSub(base[len("git-"):], rest, c.gitHere())
	case base == "gh":
		c.gh(rest)
	case shells[base]:
		c.shell(rest, redirs)
	case otherShells[base]:
		if len(rest) == 1 && !rest[0].dyn && rest[0].val == "--version" {
			return
		}
		c.denyf("C4", "", "%s is a shell the guard does not parse", base)
	case prefixes[base]:
		c.prefix(base, rest, redirs)
	case base == "eval":
		c.eval(rest)
	case base == "trap":
		c.trap(rest)
	case base == "alias":
		c.alias(rest)
	case base == "source" || base == ".":
		c.source(rest)
	case base == "find":
		c.find(rest)
	case base == "watch":
		c.watch(rest)
	case base == "xargs":
		c.xargs(rest)
	case base == "parallel":
		c.parallel(rest)
	case base == "cd" || base == "pushd" || base == "popd":
		c.cd(base, rest)
	case base == "shopt":
		c.shopt(rest)
	case base == "set":
		c.setBuiltin(rest)
	case declBuiltins[base]:
		c.declArgs(rest)
	default:
		c.secretReaderFiles(base, rest)
		if c.err != nil {
			return
		}
		if gateWriters[base] {
			c.gateWriter(base, rest)
		}
		if !gateWriters[base] || base == "sed" {
			c.optionWriter(base, rest) // sed writes through w too
		}
		if c.err != nil || c.nonExec(base, rest) {
			return
		}
		if runners[base] {
			c.runnerOperands(base, rest)
		}
		c.triggerRule(rest)
	}
}

// runnerOperands is C8 for a command on the runners list: it runs a command
// line made of its operands, so each must be written out for C8 to read.
func (c *checker) runnerOperands(base string, args []field) {
	for _, a := range args {
		if a.dyn {
			c.denyf("C8", "the command run directly, without the wrapper, with its arguments written out",
				"%s runs a command, and its argument %s is not written out, so the guard cannot tell what runs", base, a.show())
			return
		}
	}
}

// commandName applies C1: basename, case-insensitive; a dynamic name only
// through a static final /name that cannot split.
func (c *checker) commandName(f field) (string, bool) {
	if !f.dyn {
		return strings.ToLower(baseName(f.val)), true
	}
	i := strings.LastIndex(f.suffix, "/")
	if f.split || i < 0 || i == len(f.suffix)-1 {
		c.denyf("C1", "the command name written out", "the command name %s is not written out, so the guard cannot tell what runs", f.show())
		return "", false
	}
	return strings.ToLower(f.suffix[i+1:]), true
}

func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (c *checker) nonExec(base string, args []field) bool {
	switch base {
	case "rg":
		for _, a := range args {
			if a.dyn || a.val == "--pre" || strings.HasPrefix(a.val, "--pre=") {
				return false
			}
		}
		return true
	case "man":
		c.manPager(args)
		return true
	case "mise", "brew":
		if len(args) == 0 {
			return true
		}
		first := args[0]
		if first.dyn || strings.HasPrefix(first.val, "-") {
			return false
		}
		if base == "mise" {
			return !miseRunners[first.val]
		}
		return !brewRunners[first.val]
	default:
		return nonexec[base] || quietBuiltins[base]
	}
}

// manPager is C8 for man, which runs its -P (or GNU --pager) value through
// sh: the value is checked as a command line, and one that is not written
// out denies. The other value options (-M, -S, -m, -p) are skipped.
func (c *checker) manPager(args []field) {
	check := func(v field) {
		if v.dyn {
			c.deny("C8", "man -P with a pager written out, or MANPAGER written out", "man -P runs its value as a command, and the value is not written out")
			return
		}
		c.checkCommandText(v.val + " x")
	}
	for i := 0; i < len(args) && c.err == nil; i++ {
		a := args[i]
		switch {
		case a.dyn:
			if strings.HasPrefix(a.prefix, "-") {
				c.deny("C8", "man -P with a pager written out, or MANPAGER written out", "a man option is not written out, so its pager cannot be checked")
			}
		case a.val == "--":
			return
		case a.val == "--pager" && i+1 < len(args):
			check(args[i+1])
			i++
		case strings.HasPrefix(a.val, "--pager="):
			check(field{val: strings.TrimPrefix(a.val, "--pager=")})
		case strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--"):
		cluster:
			for k := 1; k < len(a.val); k++ {
				switch ch := a.val[k]; {
				case ch == 'P':
					if rest := a.val[k+1:]; rest != "" {
						check(field{val: rest})
					} else if i+1 < len(args) {
						check(args[i+1])
						i++
					}
					break cluster
				case strings.IndexByte("MSmp", ch) >= 0:
					if a.val[k+1:] == "" {
						i++
					}
					break cluster
				default:
				}
			}
		default:
		}
	}
}

// triggerRule is C8: a command the guard does not know denies when an
// argument names git, gh or a shell. It also applies C9 to operands.
func (c *checker) triggerRule(args []field) {
	for _, a := range args {
		if a.dyn {
			continue
		}
		if strings.EqualFold(baseName(a.val), "sign-release.sh") {
			c.deny("C9", "sign-release.sh is Sev's to run", "")
			return
		}
		for _, cand := range triggerCandidates(a.val) {
			if triggers[strings.ToLower(baseName(cand))] {
				c.denyf("C8", "the git, gh or shell command run directly, without the wrapper", "this command runs %s through a program the guard does not parse", cand)
				return
			}
		}
	}
}

func triggerCandidates(v string) []string {
	out := []string{v}
	if f := strings.Fields(v); len(f) > 0 {
		out = append(out, f[0])
	}
	// --opt=VALUE and NAME=VALUE, as in --runner='env git push' or
	// ssh -o ProxyCommand=...: every word of the value counts.
	if _, val, ok := strings.Cut(v, "="); ok {
		out = append(out, val)
		out = append(out, strings.Fields(val)...)
	}
	return out
}

// gateWords is C9 for every command: the demo-day override and the two
// secret paths.
func (c *checker) gateWords(args []field) {
	recursive := false
	if len(args) > 0 && !args[0].dyn {
		base := strings.ToLower(baseName(args[0].val))
		recursive = recursiveReader(base, args[1:])
		// rg, ag and grep -r search the current directory when no path is
		// given.
		if recursive && (base == "rg" || base == "ag" || base == "ack" || strings.HasSuffix(base, "grep")) && c.st.dirOK {
			c.secretRead(field{val: c.st.dir}, true)
		}
	}
	for _, a := range args {
		if c.err != nil {
			return
		}
		text := a.val
		if a.dyn {
			text = a.prefix
		}
		if text == demoDayFlag || strings.HasPrefix(text, demoDayFlag+"=") || (a.dyn && strings.HasPrefix(text, demoDayFlag)) {
			c.deny("C9", "--demo-day-override is Sev's to pass", "")
			return
		}
		c.secretRead(a, recursive)
	}
}

// recursiveReader reports a command that reads every file under a
// directory operand: rg, ag, ack, tar, zip, rsync and ditto, grep -r, cp -r
// and scp -r, and find with -exec or -ok.
func recursiveReader(base string, args []field) bool {
	switch base {
	case "rg", "ag", "ack", "tar", "zip", "rsync", "ditto":
		return true
	case "grep", "egrep", "fgrep", "cp", "scp":
	case "find":
		for _, a := range args {
			if !a.dyn && (a.val == "-exec" || a.val == "-execdir" || a.val == "-ok" || a.val == "-okdir") {
				return true
			}
		}
		return false
	default:
		return false
	}
	for _, a := range args {
		switch {
		case a.dyn:
		case a.val == "--":
			return false
		case a.val == "--recursive" || a.val == "--dereference-recursive" || a.val == "--directories=recurse":
			return true
		case strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--") && strings.ContainsAny(a.val[1:], "rRa"):
			return true
		default:
		}
	}
	return false
}

// secretPath is C9 for one word that a command reads or writes.
func (c *checker) secretPath(f field) { c.secretRead(f, false) }

// secretRead is C9: a word that names ~/.communitytokens or anything in
// it, or the release key under any name it starts (the .pub key aside),
// whether written out, a glob that can match them, or a path built from
// variables that can match them. recursive is set for a command that
// reads a whole directory, which then denies on a directory that holds
// them too.
func (c *checker) secretRead(f field, recursive bool) {
	const what = "the release key and ~/.communitytokens are Sev's to read"
	if f.dyn {
		if pat, ok := c.globPattern(f.word); ok {
			if c.secretPattern(pat, recursive) {
				c.deny("C9", what, "")
			}
			return
		}
		if pat, ok := c.wildcardPattern(f.word); ok && c.secretPattern(pat, recursive) {
			c.deny("C9", what, "")
			return
		}
		if mentionsSecret(f.prefix + " " + f.suffix) {
			c.deny("C9", what, "")
		}
		return
	}
	cands := []string{f.val}
	if _, v, ok := strings.Cut(f.val, "="); ok {
		cands = append(cands, v) // --file=PATH, if=PATH
	}
	for _, p := range cands {
		if strings.HasPrefix(p, "~/") {
			if c.changed["HOME"] {
				if mentionsSecret(p) {
					c.deny("C9", what, "")
					return
				}
				continue
			}
			p = c.env.home + p[1:]
		}
		abs, known := c.resolve(p)
		if (known && c.secretPattern(escapeGlob(abs), recursive)) || (!known && mentionsSecret(p)) {
			c.deny("C9", what, "")
			return
		}
	}
}

// secretReadFile is C9 for a file operand of a file-reading command or an
// input redirect: in addition to secretRead, a path built from variables
// whose directory cannot be resolved outside the secret paths denies.
func (c *checker) secretReadFile(f field, recursive bool) {
	c.secretRead(f, recursive)
	if c.err != nil || !f.dyn {
		return
	}
	if _, ok := c.globPattern(f.word); ok {
		return
	}
	if c.wildcardCanReachSecret(f.word, recursive) {
		c.deny("C9", "a file name built from variables cannot be checked against the release key and ~/.communitytokens", "the file path written out")
	}
}

// secretReaderFiles applies secretReadFile to the file operands of commands
// that read file contents.
func (c *checker) secretReaderFiles(base string, args []field) {
	recursive := recursiveReader(base, args)
	switch base {
	case "cat", "head", "tail", "less", "more", "od", "xxd", "base64", "shasum", "sha256sum", "file", "stat", "strings":
		for _, a := range args {
			if !a.dyn && (strings.HasPrefix(a.val, "-") || a.val == "-") {
				continue
			}
			c.secretReadFile(a, recursive)
		}
	case "dd":
		for _, a := range args {
			if a.dyn && strings.HasPrefix(a.prefix, "if=") {
				c.deny("C9", "a file name built from variables cannot be checked against the release key and ~/.communitytokens", "the file path written out")
				return
			}
		}
	case "cp", "scp", "rsync", "ditto":
		var operands []field
		for _, a := range args {
			if !a.dyn && strings.HasPrefix(a.val, "-") {
				continue
			}
			operands = append(operands, a)
		}
		for i := 0; i < len(operands)-1; i++ {
			c.secretReadFile(operands[i], recursive)
		}
	default:
	}
}

var ifsArithAssignRE = regexp.MustCompile(`\bIFS\s*(?:[+\-*/%&|^]?=|\+\+|--)`)

// letClause denies a direct arithmetic assignment to IFS in a let clause.
func (c *checker) letClause(cmd *syntax.LetClause) {
	for _, ex := range cmd.Exprs {
		if c.err != nil {
			return
		}
		if arithAssignsIFS(ex) {
			c.deny("E1", "assigning IFS in arithmetic changes word splitting for later commands", "")
			return
		}
	}
}

// testClause denies a direct arithmetic assignment to IFS inside [[ ... ]].
func (c *checker) testClause(cmd *syntax.TestClause) {
	syntax.Walk(cmd, func(n syntax.Node) bool {
		if c.err != nil {
			return false
		}
		bt, ok := n.(*syntax.BinaryTest)
		if !ok || !isArithTestOp(bt.Op) {
			return true
		}
		for _, side := range []syntax.TestExpr{bt.X, bt.Y} {
			if w, ok := side.(*syntax.Word); ok && ifsArithAssignRE.MatchString(wordSource(w)) {
				c.deny("E1", "assigning IFS in an arithmetic test changes word splitting for later commands", "")
				return false
			}
		}
		return true
	})
}

func arithAssignsIFS(ex syntax.ArithmExpr) bool {
	found := false
	syntax.Walk(ex, func(n syntax.Node) bool {
		if found {
			return false
		}
		switch m := n.(type) {
		case *syntax.BinaryArithm:
			if w, ok := m.X.(*syntax.Word); ok && arithAssign(m.Op) && w.Lit() == "IFS" {
				found = true
			}
		case *syntax.UnaryArithm:
			if w, ok := m.X.(*syntax.Word); ok && (m.Op == syntax.Inc || m.Op == syntax.Dec) && w.Lit() == "IFS" {
				found = true
			}
		case *syntax.Word:
			if ifsArithAssignRE.MatchString(wordSource(m)) {
				found = true
			}
		default:
		}
		return !found
	})
	return found
}

// shopt denies shell option changes (-s, -u) and dynamic arguments (E1).
// Read-only queries (shopt, shopt -q, shopt -p) stay allowed.
func (c *checker) shopt(args []field) {
	for _, a := range args {
		if a.dyn {
			c.deny("E1", "a shopt argument is not written out, so the guard cannot tell whether it changes shell options", "")
			return
		}
		if a.val == "--" {
			return
		}
		if strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--") && strings.ContainsAny(a.val[1:], "su") {
			c.deny("E1", "shopt -s and shopt -u change shell expansion options such as dotglob and extglob", "")
			return
		}
	}
}

// setBuiltin denies set -o and set +o option changes (E1). Bare set -o,
// set -x, set -a and set -- stay allowed.
func (c *checker) setBuiltin(args []field) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.dyn {
			if a.prefix == "" || strings.HasPrefix(a.prefix, "-") || strings.HasPrefix(a.prefix, "+") {
				c.deny("E1", "a set option is not written out, so the guard cannot tell whether it changes shell options", "")
				return
			}
			return
		}
		v := a.val
		if v == "--" || v == "-" || (!strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "+")) {
			return
		}
		for k := 1; k < len(v); k++ {
			if v[k] == 'o' {
				if k+1 < len(v) || i+1 < len(args) {
					c.deny("E1", "set -o and set +o change shell options that alter how commands expand", "")
					return
				}
			}
		}
	}
}

func mentionsSecret(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, ".communitytokens") || strings.Contains(s, "ct_release_ed25519")
}

// secretPattern reports whether an absolute path pattern can name the
// secret directory or anything in it, or the release key; with recursive,
// a directory above either counts too. Segments compare case-insensitively,
// matching leading dots and globstar (**) conservatively.
func (c *checker) secretPattern(pat string, recursive bool) bool {
	segs := splitPath(pat)
	dir := splitPath(escapeGlob(filepath.Join(c.env.home, ".communitytokens")))
	key := splitPath(escapeGlob(filepath.Join(c.env.home, ".ssh", "ct_release_ed25519")))
	targetDir := unescapeSegs(dir)
	targetKey := unescapeSegs(key)
	if matchSegsPrefix(segs, targetDir) {
		return true
	}
	if matchSegsKey(segs, targetKey) {
		return true
	}
	if recursive {
		for _, target := range [][]string{targetDir, targetKey} {
			if len(segs) < len(target) && matchSegsExact(segs, target[:len(segs)]) {
				return true
			}
		}
	}
	return false
}

func unescapeSegs(segs []string) []string {
	out := make([]string, len(segs))
	for i, s := range segs {
		out[i] = unescape(s, false)
	}
	return out
}

// matchSegsPrefix reports whether patSegs can match target or a path under it.
func matchSegsPrefix(patSegs, target []string) bool {
	if len(target) == 0 {
		return true
	}
	if len(patSegs) == 0 {
		return false
	}
	if patSegs[0] == "**" {
		return matchSegsPrefix(patSegs[1:], target) || matchSegsPrefix(patSegs, target[1:])
	}
	return segMatch(patSegs[0], target[0]) && matchSegsPrefix(patSegs[1:], target[1:])
}

// matchSegsExact reports whether patSegs can match target exactly.
func matchSegsExact(patSegs, target []string) bool {
	if len(patSegs) == 0 {
		return len(target) == 0
	}
	if patSegs[0] == "**" {
		if matchSegsExact(patSegs[1:], target) {
			return true
		}
		return len(target) > 0 && matchSegsExact(patSegs, target[1:])
	}
	if len(target) == 0 {
		return false
	}
	return segMatch(patSegs[0], target[0]) && matchSegsExact(patSegs[1:], target[1:])
}

// matchSegsKey matches the release key directory and key filename (excluding .pub).
func matchSegsKey(patSegs, targetKey []string) bool {
	if len(patSegs) == 0 || len(targetKey) == 0 {
		return false
	}
	last := patSegs[len(patSegs)-1]
	dirPat := patSegs[:len(patSegs)-1]
	keyDir := targetKey[:len(targetKey)-1]
	if last == "**" {
		return matchSegsPrefix(patSegs, keyDir)
	}
	if !matchSegsExact(dirPat, keyDir) {
		return false
	}
	if globIndex(last) >= 0 {
		return segMatch(last, "ct_release_ed25519")
	}
	l := strings.ToLower(unescape(last, false))
	return strings.HasPrefix(l, "ct_release_ed25519") && l != "ct_release_ed25519.pub"
}

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// segMatch matches one path segment pattern against a name conservatively,
// including leading dots so dotglob, extglob or GLOBIGNORE cannot hide a
// dot-prefixed name.
func segMatch(pattern, name string) bool {
	if pattern == "**" {
		return true
	}
	if globIndex(pattern) < 0 {
		return strings.EqualFold(unescape(pattern, false), name)
	}
	pattern = strings.ReplaceAll(pattern, "[!", "[^") // bash's negated class
	ok, err := filepath.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err != nil || ok
}

// resolve joins p to the current directory; known is false when the
// directory is not known and p is relative.
func (c *checker) resolve(p string) (string, bool) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), true
	}
	if !c.st.dirOK {
		return "", false
	}
	return filepath.Join(c.st.dir, p), true
}

// --- cd (G8) -----------------------------------------------------------------

func (c *checker) cd(base string, args []field) {
	if base == "popd" {
		c.st.dirOK = false
		return
	}
	i := 0
	for i < len(args) && !args[i].dyn && strings.HasPrefix(args[i].val, "-") && args[i].val != "-" {
		if args[i].val == "--" {
			i++
			break
		}
		i++
	}
	if i >= len(args) {
		if base == "cd" && !c.changed["HOME"] {
			c.st.dir, c.st.dirOK = c.env.home, true
		} else {
			c.st.dirOK = false
		}
		return
	}
	t := args[i]
	switch {
	case t.dyn:
		if c.st.dirOK && isToplevelSubst(t.word) {
			if top, err := c.env.repo.Toplevel(c.st.dir); err == nil {
				c.st.dir = top
				return
			}
		}
		c.st.dirOK = false
	case t.val == "-" || strings.HasPrefix(t.val, "+") || (base == "pushd" && strings.HasPrefix(t.val, "-")):
		c.st.dirOK = false
	case filepath.IsAbs(t.val):
		c.st.dir, c.st.dirOK = filepath.Clean(t.val), true
	case c.st.dirOK:
		c.st.dir = filepath.Join(c.st.dir, t.val)
	default:
	}
}

// isToplevelSubst matches "$(git rev-parse --show-toplevel)".
func isToplevelSubst(w *syntax.Word) bool {
	if w == nil || len(w.Parts) != 1 {
		return false
	}
	dq, ok := w.Parts[0].(*syntax.DblQuoted)
	if !ok || len(dq.Parts) != 1 {
		return false
	}
	cs, ok := dq.Parts[0].(*syntax.CmdSubst)
	if !ok || len(cs.Stmts) != 1 || len(cs.Stmts[0].Redirs) != 0 {
		return false
	}
	call, ok := cs.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok || len(call.Assigns) != 0 || len(call.Args) != 3 {
		return false
	}
	want := []string{"git", "rev-parse", "--show-toplevel"}
	for i, a := range call.Args {
		if a.Lit() != want[i] {
			return false
		}
	}
	return true
}
