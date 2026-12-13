package main

import (
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// --- C2 prefixes ---------------------------------------------------------

func (c *checker) prefix(base string, args []field, redirs []*syntax.Redirect) {
	var rest []field
	var ok bool
	switch base {
	case "command":
		rest, ok = c.peelCommand(args)
	case "builtin":
		rest, ok = args, true
	case "exec":
		rest, ok = peelOptions(args, set("-c", "-l"), set("-a"), nil)
	case "time":
		rest, ok = peelOptions(args, set("-p", "-l"), set("-o", "-f"), nil)
	case "nice":
		rest, ok = peelOptions(args, nil, set("-n"), func(v string) bool {
			return strings.HasPrefix(v, "--adjustment=") || isNiceLevel(v)
		})
	case "nohup":
		rest, ok = peelOptions(args, nil, nil, nil)
	case "timeout":
		rest, ok = peelOptions(args, set("--preserve-status", "--foreground", "-v"), set("-s", "-k"), func(v string) bool {
			return strings.HasPrefix(v, "--signal=") || strings.HasPrefix(v, "--kill-after=")
		})
		if ok && len(rest) > 0 {
			if rest[0].dyn {
				c.deny("C2", "timeout's duration is not written out", "")
				return
			}
			rest = rest[1:]
		}
	case "stdbuf":
		rest, ok = peelOptions(args, nil, set("-i", "-o", "-e"), func(v string) bool {
			return len(v) > 2 && (strings.HasPrefix(v, "-i") || strings.HasPrefix(v, "-o") || strings.HasPrefix(v, "-e"))
		})
	case "env":
		rest, ok = c.peelEnv(args)
	default:
	}
	if c.err != nil {
		return
	}
	if !ok {
		c.denyf("C2", "the command without the wrapper, or the wrapper with only the options the guard lists", "%s has an option the guard does not list (env -S, -C, -P, -L and -v always deny)", base)
		return
	}
	c.exec(rest, redirs)
}

func isNiceLevel(v string) bool {
	if len(v) < 2 || v[0] != '-' {
		return false
	}
	for _, ch := range v[1:] {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// peelOptions drops a prefix's options: flags, options with a separate value, and
// any accepted by extra. ok is false on any other option.
func peelOptions(args []field, flags, withValue map[string]bool, extra func(string) bool) ([]field, bool) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a.dyn || !strings.HasPrefix(a.val, "-") || a.val == "-" {
			break
		}
		switch {
		case a.val == "--":
			return args[i+1:], true
		case flags[a.val]:
			i++
		case withValue[a.val]:
			if i+1 >= len(args) || args[i+1].dyn {
				return nil, false
			}
			i += 2
		case extra != nil && extra(a.val):
			i++
		default:
			return nil, false
		}
	}
	return args[i:], true
}

func (c *checker) peelCommand(args []field) ([]field, bool) {
	i := 0
	for i < len(args) && !args[i].dyn && strings.HasPrefix(args[i].val, "-") {
		switch args[i].val {
		case "-p":
			i++
		case "-v", "-V":
			return nil, true // a query: nothing runs
		case "--":
			return args[i+1:], true
		default:
			return nil, false
		}
	}
	return args[i:], true
}

func (c *checker) peelEnv(args []field) ([]field, bool) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a.dyn {
			name, _, ok := strings.Cut(a.prefix, "=")
			if ok && validName(name) && !a.split {
				c.checkEnv(name, "", false)
				if c.err != nil {
					return nil, true
				}
				i++
				continue
			}
			break
		}
		v := a.val
		switch {
		case v == "-i" || v == "--ignore-environment" || v == "-" || v == "-0" || v == "--null":
			i++
		case v == "-u" || v == "--unset":
			if i+1 >= len(args) || args[i+1].dyn {
				return nil, false
			}
			i += 2
		case strings.HasPrefix(v, "--unset=") || (strings.HasPrefix(v, "-u") && len(v) > 2 && !strings.ContainsAny(v[2:], "=")):
			i++
		case v == "--":
			i++
			for i < len(args) && !args[i].dyn && isAssignment(args[i].val) {
				name, val, _ := strings.Cut(args[i].val, "=")
				c.checkEnv(name, val, true)
				i++
			}
			return args[i:], true
		case strings.HasPrefix(v, "-"):
			return nil, false
		case isAssignment(v):
			name, val, _ := strings.Cut(v, "=")
			c.checkEnv(name, val, true)
			if c.err != nil {
				return nil, true
			}
			i++
		default:
			return args[i:], true
		}
	}
	return args[i:], true
}

func isAssignment(v string) bool {
	name, _, ok := strings.Cut(v, "=")
	return ok && validName(name)
}

// --- C3 shells -----------------------------------------------------------

func (c *checker) shell(args []field, redirs []*syntax.Redirect) {
	if len(args) == 1 && !args[0].dyn && (args[0].val == "--version" || args[0].val == "--help") {
		return
	}
	sawC := false
	i := 0
options:
	for i < len(args) {
		a := args[i]
		if a.dyn {
			break
		}
		v := a.val
		switch {
		case v == "--login" || v == "--norc" || v == "--noprofile" || v == "--posix":
			i++
		case len(v) >= 2 && v[0] == '-' && v[1] != '-':
			words := 0
			for _, ch := range v[1:] {
				switch ch {
				case 'c':
					sawC = true
				case 'e', 'u', 'x', 'v', 'l', 'n':
				case 'o':
					words++
				default:
					c.denyf("C3", "`bash -c '...'` with single quotes, or `bash script.sh`", "the shell option %s can read commands from somewhere the guard cannot see", v)
					return
				}
			}
			i++
			for ; words > 0 && i < len(args); words-- {
				if args[i].dyn {
					c.deny("C3", "a shell -o option name is not written out", "")
					return
				}
				i++
			}
		case strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+"):
			c.denyf("C3", "`bash -c '...'` with single quotes, or `bash script.sh`", "the shell option %s can read commands from somewhere the guard cannot see", v)
			return
		default:
			break options
		}
	}
	ops := args[i:]
	if sawC {
		if len(ops) == 0 {
			return
		}
		if ops[0].dyn {
			c.deny("C3", "a shell -c string is not written out", "`sh -c '...'` with single quotes")
			return
		}
		c.checkCommandText(ops[0].val)
		return
	}
	if len(ops) > 0 {
		c.scriptOperand(ops[0], "C3")
		return
	}
	r := stdinRedirect(redirs)
	if r != nil && (r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc || r.Op == syntax.WordHdoc) {
		text, ok := c.stdinText(r)
		if !ok {
			c.deny("C3", "the here-document a shell reads is not static text", "a quoted here-document (<<'EOF')")
			return
		}
		c.checkCommandText(text)
		return
	}
	c.deny("C3", "a shell reading commands from a pipe or stdin cannot be checked", "`bash -c '...'`, `bash script.sh` or a quoted here-document")
}

// scriptOperand applies C3's script rule: static, not -, outside /dev and
// /proc.
func (c *checker) scriptOperand(f field, rule string) {
	if f.dyn {
		c.denyf(rule, "the script path written out", "the script %s is not written out", f.show())
		return
	}
	if strings.EqualFold(baseName(f.val), "sign-release.sh") {
		c.deny("C9", "sign-release.sh is Sev's to run", "")
		return
	}
	if bad := c.scriptPathProblem(f.val); bad != "" {
		c.deny(rule, bad, "a script file in the repository")
	}
}

func (c *checker) scriptPathProblem(p string) string {
	if p == "-" {
		return "reads the script from stdin"
	}
	abs, known := c.resolve(p)
	if !known {
		return "names a relative script while the directory is not known"
	}
	l := strings.ToLower(abs)
	for _, root := range []string{"/dev", "/proc"} {
		if l == root || strings.HasPrefix(l, root+"/") {
			return "reads " + abs + ", which is a device or process file, not a script the agent can show"
		}
	}
	return ""
}

// --- C5 -------------------------------------------------------------------

func (c *checker) eval(args []field) {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a.dyn {
			c.deny("C5", "eval runs text that is not written out", "the command written out without eval")
			return
		}
		parts = append(parts, a.val)
	}
	if len(parts) > 0 {
		c.parse(strings.Join(parts, " "))
	}
}

func (c *checker) trap(args []field) {
	i := 0
	if i < len(args) && !args[i].dyn { // the first word: a listing option, --, a refused option, or the action
		v := args[i].val
		switch {
		case v == "-l" || v == "-p" || v == "-P":
			return
		case v == "--":
			i++
		case strings.HasPrefix(v, "-") && v != "-":
			c.denyf("C5", "`trap '...' EXIT`", "trap option %s is not on the guard's list", v)
			return
		}
	}
	if i >= len(args) {
		return
	}
	action := args[i]
	if action.dyn {
		c.deny("C5", "a trap action is not written out", "`trap '...'` with single quotes")
		return
	}
	if action.val == "-" || action.val == "" {
		return
	}
	c.later(func() { c.parse(action.val) })
}

func (c *checker) alias(args []field) {
	for _, a := range args {
		if a.dyn {
			c.deny("C5", "an alias value is not written out", "the command written out")
			return
		}
		name, value, ok := strings.Cut(a.val, "=")
		if !ok || strings.HasPrefix(a.val, "-") {
			continue
		}
		if first := firstWord(value); first != "" {
			b := strings.ToLower(baseName(first))
			if triggers[b] || runners[b] || prefixes[b] || b == "eval" || b == "source" || b == "." || b == "trap" || b == "alias" {
				c.denyf("C5", "the command written out each time", "the alias %s runs %s, which the guard can only check where it is written out", name, first)
				return
			}
		} else if strings.TrimSpace(value) != "" {
			c.denyf("C5", "the command written out each time", "the alias %s does not start with a command the guard can read", name)
			return
		}
		c.later(func() { c.parse(value) })
		if c.err != nil {
			return
		}
	}
}

// firstWord returns the static first word of a command line, or "".
func firstWord(text string) string {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
	if err != nil || len(f.Stmts) == 0 {
		return ""
	}
	call, ok := f.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return ""
	}
	if lit := call.Args[0].Lit(); lit != "" {
		return lit
	}
	var b strings.Builder
	for _, p := range call.Args[0].Parts {
		switch p := p.(type) {
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.Lit:
			b.WriteString(unescape(p.Value, false))
		default:
			return ""
		}
	}
	return b.String()
}

func (c *checker) source(args []field) {
	if len(args) == 0 {
		return
	}
	c.scriptOperand(args[0], "C5")
}

// --- C6 ---------------------------------------------------------------------

func (c *checker) find(args []field) {
	var rest []field
	writes := false // -delete, or an -exec that writes the files found
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.dyn && a.val == "-delete" {
			writes = true
		}
		if a.dyn || (a.val != "-exec" && a.val != "-execdir" && a.val != "-ok" && a.val != "-okdir") {
			rest = append(rest, a)
			continue
		}
		j := i + 1
		for j < len(args) {
			if !args[j].dyn && (args[j].val == ";" || (args[j].val == "+" && j > i+1 && !args[j-1].dyn && args[j-1].val == "{}")) {
				break
			}
			j++
		}
		sub := args[i+1 : j]
		if len(sub) > 0 {
			if !sub[0].dyn && sub[0].val == "{}" {
				c.deny("C6", "find -exec with {} as the command runs whatever file it finds", "")
				return
			}
			if writesArgs(sub) && holdsFound(sub) {
				writes = true
			}
			c.subshell(func() { c.exec(sub, nil) })
			if c.err != nil {
				return
			}
		}
		i = j
	}
	if writes {
		c.findWrites(args)
	}
	c.triggerRule(rest)
}

func holdsFound(sub []field) bool {
	for _, f := range sub[1:] {
		if f.dyn || strings.Contains(f.val, "{}") {
			return true
		}
	}
	return false
}

// findWrites records find's start paths as tree writes when what it finds
// is written (G4), unless a -name test leaves out every gate file.
func (c *checker) findWrites(args []field) {
	var roots []field
	i := 0
	for i < len(args) && !args[i].dyn && set("-H", "-L", "-P", "-E", "-X", "-d", "-s", "-x")[args[i].val] {
		i++
	}
	for ; i < len(args); i++ {
		a := args[i]
		if !a.dyn && (strings.HasPrefix(a.val, "-") || a.val == "(" || a.val == "!") {
			break
		}
		roots = append(roots, a)
	}
	if len(roots) == 0 {
		roots = []field{{val: "."}}
	}
	if findCanHit(args[i:], guardBaseNames) {
		for _, r := range roots {
			c.guardWrite(r, true)
		}
		if c.err != nil {
			return
		}
	}
	if !findCanHit(args[i:], gateBaseNames) {
		return
	}
	for _, r := range roots {
		if r.dyn {
			c.writes = append(c.writes, gateWrite{unresolved: true})
			continue
		}
		abs, known := c.resolve(r.val)
		if !known {
			c.writes = append(c.writes, gateWrite{unresolved: true})
			continue
		}
		c.writes = append(c.writes, gateWrite{path: realPath(abs), tree: true})
	}
}

// gateBaseNames are the names a find -name test would need to match to
// reach the hooks or .git/config.
var gateBaseNames = []string{".githooks", "pre-commit", "commit-msg", "pre-push", "config", ".git"}

// guardBaseNames are the names it would need to match to reach the files
// guardWrite protects.
var guardBaseNames = []string{".claude", "hooks", "guard-bash.sh", "stop-check.sh", "settings.json", "settings.local.json"}

// findCanHit reports whether a find expression can select a file with one
// of names: false only when a -name or -iname test, with no -o or ! to undo
// it, matches none of them.
func findCanHit(expr []field, names []string) bool {
	for _, f := range expr {
		if !f.dyn && set("-o", "-or", ",", "!", "-not")[f.val] {
			return true
		}
	}
	for i := 0; i+1 < len(expr); i++ {
		t := expr[i]
		if t.dyn || (t.val != "-name" && t.val != "-iname") || expr[i+1].dyn {
			continue
		}
		hit := false
		for _, n := range names {
			if ok, err := filepath.Match(strings.ToLower(expr[i+1].val), n); err != nil || ok {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// writesArgs reports a command that writes the files named in its
// arguments: a gate writer, or git with a subcommand that writes the work
// tree.
func writesArgs(argv []field) bool {
	if len(argv) == 0 || argv[0].dyn {
		return false
	}
	base := strings.ToLower(baseName(argv[0].val))
	switch {
	case base == "sed" || base == "perl":
		return inPlace(base, argv[1:])
	case gateWriters[base]:
		return true
	case base == "git":
		for _, f := range argv[1:] {
			if f.dyn || !strings.HasPrefix(f.val, "-") {
				return f.dyn || gitTreeWriters[f.val]
			}
		}
	case strings.HasPrefix(base, "git-"):
		return gitTreeWriters[strings.TrimPrefix(base, "git-")]
	default:
	}
	return false
}

// gitTreeWriters are the git subcommands whose operands name files they
// write in the work tree.
var gitTreeWriters = set("rm", "mv", "checkout", "restore", "update-index", "stash", "apply", "reset",
	"sparse-checkout", "read-tree", "am")

func (c *checker) watch(args []field) {
	execMode := false
	longFlags := set("--differences", "--no-title", "--chgexit", "--errexit", "--color", "--beep", "--precise", "--no-wrap")
	i := 0
options:
	for i < len(args) {
		a := args[i]
		if a.dyn || !strings.HasPrefix(a.val, "-") {
			break
		}
		v := a.val
		switch {
		case v == "--":
			i++
			break options
		case v == "-n" || v == "--interval":
			i += 2
			continue
		case strings.HasPrefix(v, "--interval="):
		case v == "--exec":
			execMode = true
		case strings.HasPrefix(v, "--"):
			if !longFlags[strings.SplitN(v, "=", 2)[0]] {
				c.denyf("C6", "", "watch option %s is not on the guard's list", v)
				return
			}
		default:
		cluster:
			for k := 1; k < len(v); k++ {
				switch ch := v[k]; {
				case ch == 'n':
					break cluster // -n5: the rest is the interval
				case ch == 'x':
					execMode = true
				case strings.IndexByte("dtgecbpw", ch) >= 0:
				default:
					c.denyf("C6", "", "watch option %s is not on the guard's list", v)
					return
				}
			}
		}
		i++
	}
	rest := args[min(i, len(args)):]
	if execMode {
		c.subshell(func() { c.exec(rest, nil) })
		return
	}
	parts := make([]string, 0, len(rest))
	for _, a := range rest {
		if a.dyn {
			c.deny("C6", "watch runs text that is not written out", "")
			return
		}
		parts = append(parts, a.val)
	}
	if len(parts) > 0 {
		c.checkCommandText(strings.Join(parts, " "))
	}
}

// --- C7 ---------------------------------------------------------------------

func (c *checker) xargs(args []field) {
	replace := ""
	i := 0
loop:
	for i < len(args) {
		a := args[i]
		if a.dyn {
			if strings.HasPrefix(a.prefix, "-") {
				c.deny("C7", "an xargs option is not written out", "")
				return
			}
			break
		}
		v := a.val
		switch {
		case v == "--":
			i++
			break loop
		case !strings.HasPrefix(v, "-") || v == "-":
			break loop
		case strings.HasPrefix(v, "--"):
			name, val, hasEq := strings.Cut(v, "=")
			switch name {
			case "--null", "--no-run-if-empty", "--verbose", "--interactive", "--show-limits", "--exit", "--open-tty":
				if hasEq {
					c.denyf("C7", "", "xargs option %s takes no value", v)
					return
				}
			case "--max-args", "--max-lines", "--max-procs", "--max-chars", "--eof", "--delimiter", "--arg-file", "--process-slot-var":
				if !hasEq {
					c.denyf("C7", "", "xargs option %s needs =value", v)
					return
				}
			case "--replace":
				replace = "{}"
				if hasEq {
					replace = val
				}
			default:
				c.denyf("C7", "", "xargs option %s is not on the guard's list", v)
				return
			}
		default:
		cluster:
			for k := 1; k < len(v); k++ {
				ch := v[k]
				switch {
				case strings.IndexByte("0oprtx", ch) >= 0:
				case strings.IndexByte("nLPsEIJRSda", ch) >= 0:
					val := v[k+1:]
					if val == "" {
						if i+1 >= len(args) || args[i+1].dyn {
							c.denyf("C7", "", "the value of xargs -%c is missing or not written out", ch)
							return
						}
						i++
						val = args[i].val
					}
					if ch == 'I' || ch == 'J' {
						replace = val
					}
					break cluster
				case strings.IndexByte("eil", ch) >= 0:
					if ch == 'i' {
						replace = "{}"
						if v[k+1:] != "" {
							replace = v[k+1:]
						}
					}
					break cluster
				default:
					c.denyf("C7", "", "xargs option %s is not on the guard's list", v)
					return
				}
			}
		}
		i++
	}
	c.runTarget("xargs", args[i:], replace)
}

// runTarget applies C7's target rule to the command xargs or parallel runs
// with more arguments appended, then checks what is written out.
func (c *checker) runTarget(runner string, target []field, replace string) {
	if len(target) == 0 {
		return // xargs runs echo
	}
	t := target[0]
	if t.dyn {
		c.denyf("C7", "the command run directly", "the command %s runs is not written out", runner)
		return
	}
	if replace != "" && strings.Contains(t.val, replace) {
		c.denyf("C7", "", "the command %s runs is the replace string, so it is whatever arrives on stdin", runner)
		return
	}
	if writesArgs(target) {
		// The files come from stdin or :::, so any of them may be a gate file,
		// or one of the guard's own when the input names .claude.
		if c.mentionsClaude() {
			c.deny("C9", "the guard's hook files and the Claude Code settings are Sev's to change, and this input feeds a writer paths that may name them", "")
			return
		}
		c.writes = append(c.writes, gateWrite{unresolved: true})
	}
	base := strings.ToLower(baseName(t.val))
	switch {
	case runners[base]:
		c.denyf("C7", "the command run directly", "%s into %s runs commands the guard cannot see", runner, base)
		return
	case base == "git" || strings.HasPrefix(base, "git-"):
		sub := strings.TrimPrefix(base, "git-")
		if base == "git" {
			if len(target) < 2 || target[1].dyn || strings.HasPrefix(target[1].val, "-") {
				c.denyf("C7", "`git <subcommand>` run directly", "%s into git with a global option or no subcommand cannot be checked", runner)
				return
			}
			sub = target[1].val
		}
		if !tierF[sub] || xargsUnsafeGit[sub] {
			c.denyf("C7", "the git command run directly", "%s into git %s appends arguments the guard cannot see", runner, sub)
			return
		}
		if gitBranchMovers[sub] {
			c.moved(c.gitHere())
		}
	case base == "gh":
		if len(target) < 3 || target[1].dyn || target[2].dyn {
			c.denyf("C7", "the gh command run directly", "%s into gh must name a read-only group and verb", runner)
			return
		}
		verbs, ok := ghReads[target[1].val]
		if !ok || (!verbs["*"] && !verbs[target[2].val]) {
			c.denyf("C7", "the gh command run directly", "%s into gh %s %s is not a read", runner, target[1].val, target[2].val)
			return
		}
	default:
	}
	c.subshell(func() { c.exec(target, nil) })
}

// xargsUnsafeGit are Tier F subcommands whose checks need every argument.
var xargsUnsafeGit = set("archive", "clone", "fetch", "ls-remote", "submodule", "bisect", "grep")

// gitBranchMovers can move the branch with appended arguments.
var gitBranchMovers = set("checkout", "switch", "branch", "symbolic-ref", "update-ref", "remote", "bisect", "worktree")

func (c *checker) parallel(args []field) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a.dyn {
			if strings.HasPrefix(a.prefix, "-") {
				c.deny("C7", "a parallel option is not written out", "")
				return
			}
			break
		}
		v := a.val
		if !strings.HasPrefix(v, "-") || v == "-" {
			break
		}
		switch {
		case v == "-j" || v == "--jobs" || v == "-n" || v == "--max-args":
			i += 2
			continue
		case strings.HasPrefix(v, "-j") || strings.HasPrefix(v, "--jobs=") || strings.HasPrefix(v, "--max-args="):
		case set("-k", "--keep-order", "-0", "--null", "-X", "-m", "--bar", "--eta", "--progress", "-v", "--verbose",
			"--dry-run", "--tag", "--line-buffer", "--group", "--ungroup", "-u")[v]:
		default:
			c.denyf("C7", "", "parallel option %s is not on the guard's list", v)
			return
		}
		i++
	}
	j := i
	for j < len(args) && (args[j].dyn || !strings.HasPrefix(args[j].val, ":::")) {
		j++
	}
	cmd := args[i:j]
	if len(cmd) == 0 {
		c.deny("C7", "parallel with no command runs what arrives on stdin or after :::", "the command run directly")
		return
	}
	parts := make([]string, 0, len(cmd))
	for _, a := range cmd {
		if a.dyn {
			c.deny("C7", "the command parallel runs is not written out", "")
			return
		}
		parts = append(parts, a.val)
	}
	text := strings.Join(parts, " ")
	var toks []field
	for _, t := range strings.Fields(text) {
		toks = append(toks, field{val: t})
	}
	c.runTarget("parallel", toks, "{")
	if c.err != nil {
		return
	}
	c.checkCommandText(text)
}

// --- G4 gate writers -----------------------------------------------------------

func (c *checker) gateWriter(base string, args []field) {
	switch base {
	case "sed", "perl":
		if !inPlace(base, args) {
			return
		}
	case "patch":
		// patch reads the files to change from the patch itself, or takes
		// the file as an operand.
		for _, a := range args {
			if !a.dyn && (a.val == "--dry-run" || a.val == "-C" || a.val == "--check") {
				return
			}
		}
		for _, a := range args {
			if a.dyn || !strings.HasPrefix(a.val, "-") {
				c.guardWrite(a, false)
			}
		}
		c.writes = append(c.writes, gateWrite{unresolved: true})
		return
	case "dd":
		for _, a := range args {
			if a.dyn && strings.HasPrefix(a.prefix, "of=") {
				c.guardWrite(a, false)
				c.writes = append(c.writes, gateWrite{unresolved: true})
			} else if !a.dyn && strings.HasPrefix(a.val, "of=") {
				out := field{val: strings.TrimPrefix(a.val, "of=")}
				c.guardWrite(out, false)
				c.recordWrite(out, false)
			}
		}
		return
	default:
	}
	var operands []field
	for _, a := range args {
		if !a.dyn && strings.HasPrefix(a.val, "-") {
			continue
		}
		operands = append(operands, a)
	}
	recursive := recursiveWrite(base, args)
	copier := base == "cp" || base == "rsync" || base == "ditto" || base == "install" || base == "ln"
	for i, a := range operands {
		// chmod -R and rm -r reach everything under each operand; cp, rsync
		// and ditto copy a tree into the last one.
		last := i == len(operands)-1
		tree := recursive && (base == "chmod" || base == "rm" || last)
		if !copier || last {
			c.guardWrite(a, tree) // a copier writes only its destination
		}
		c.recordWrite(a, tree)
	}
}

// --- G4 and C9: writes by option ----------------------------------------------

// optionWriter is G4 and C9 for commands outside GATE_WRITERS that write
// files: the NONEXEC ones whose options write (sort -o, base64 -o, gofmt,
// goimports and shfmt -w, yq -i, uniq and xxd with an output operand, sed's
// w command) and any command the guard does not know, whose written-out
// arguments may name a file it writes (curl -o, go build -o, an editor).
// An unknown command's argument counts for G4 only when it names the hooks
// or a git config file, and for C9 when it names the guard's own files.
func (c *checker) optionWriter(base string, args []field) {
	targets, known := optionTargets(base, args)
	if known {
		for _, f := range targets {
			c.guardWrite(f, false)
			c.recordWrite(f, false)
		}
		return
	}
	if nonexec[base] || quietBuiltins[base] {
		return
	}
	for i := 0; i < len(args); i++ {
		if c.err != nil {
			return
		}
		a := args[i]
		if !a.dyn && (a.val == "-o" || a.val == "-O" || a.val == "--output") && i+1 < len(args) {
			c.guardWrite(args[i+1], false)
			c.recordWrite(args[i+1], false)
			if c.err != nil {
				return
			}
		} else if a.dyn && (strings.HasPrefix(a.prefix, "-o") || strings.HasPrefix(a.prefix, "-O") || strings.HasPrefix(a.prefix, "--output=")) {
			c.guardWrite(a, false)
			c.recordWrite(a, false)
			if c.err != nil {
				return
			}
		}
	}
	for _, f := range unknownTargets(args) {
		if c.err != nil {
			return
		}
		if f.dyn {
			if strings.Contains(strings.ToLower(f.prefix+" "+f.suffix), ".claude/") {
				c.deny("C9", "the guard's hook files and the Claude Code settings are Sev's to change", "")
			}
			continue
		}
		if abs, ok := c.resolve(f.val); (ok && guardFile(abs) && !strings.HasSuffix(abs, "/.claude")) || mentionsGuardFile(f.val) {
			c.deny("C9", "the guard's hook files and the Claude Code settings are Sev's to change", "")
			return
		}
		l := strings.ToLower(f.val)
		if strings.Contains(l, ".githooks") || strings.Contains(l, ".git/config") || strings.Contains(l, "config.worktree") {
			c.recordWrite(f, false)
		}
	}
}

func mentionsGuardFile(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, ".claude/hooks") || strings.Contains(l, ".claude/settings")
}

// unknownTargets are an unknown command's arguments, the value after = in
// each, and the value glued to a short option (-oFILE).
func unknownTargets(args []field) []field {
	var out []field
	for _, a := range args {
		out = append(out, a)
		if a.dyn {
			continue
		}
		if _, v, ok := strings.Cut(a.val, "="); ok && v != "" {
			out = append(out, field{val: v})
		}
		if len(a.val) > 2 && a.val[0] == '-' && a.val[1] != '-' {
			out = append(out, field{val: a.val[2:]})
		}
	}
	return out
}

// optionTargets returns the files a NONEXEC command writes through its
// options; known is false for a command not handled here.
func optionTargets(base string, args []field) (targets []field, known bool) {
	var operands []field
	for _, a := range args {
		if a.dyn || !strings.HasPrefix(a.val, "-") || a.val == "-" {
			operands = append(operands, a)
		}
	}
	switch base {
	case "sort", "base64":
		for i, a := range args {
			switch {
			case a.dyn:
			case (a.val == "-o" || a.val == "--output") && i+1 < len(args):
				targets = append(targets, args[i+1])
			case strings.HasPrefix(a.val, "--output="):
				targets = append(targets, field{val: strings.TrimPrefix(a.val, "--output=")})
			case strings.HasPrefix(a.val, "-o") && len(a.val) > 2:
				targets = append(targets, field{val: a.val[2:]})
			default:
			}
		}
		return targets, true
	case "gofmt", "goimports", "shfmt", "yq":
		flag := map[string]string{"gofmt": "-w", "goimports": "-w", "shfmt": "-w", "yq": "-i"}[base]
		for _, a := range args {
			if !a.dyn && (a.val == flag || (base == "yq" && a.val == "--inplace") || (base == "shfmt" && a.val == "--write")) {
				return operands, true
			}
		}
		return nil, true
	case "uniq", "xxd":
		if len(operands) > 1 {
			targets = append(targets, operands[1])
		}
		return targets, true
	case "sed":
		if inPlace(base, args) {
			return nil, true // gateWriter has them
		}
		for _, a := range args {
			if a.dyn {
				continue
			}
			for _, m := range sedWriteRE.FindAllStringSubmatch(a.val, -1) {
				targets = append(targets, field{val: strings.TrimSpace(m[1] + m[2])})
			}
		}
		return targets, true
	default:
		return nil, false
	}
}

// sedWriteRE finds sed's w and W commands and the s///w flag with their
// file: at the start of a command, after an address, or after s's flags.
var sedWriteRE = regexp.MustCompile(`(?:^|[;{}\n]|[0-9$/])\s*[wW]\s+([^;}\n]+)|/[gpiIeEmM0-9]*w\s+([^;}\n]+)`)

// --- C9 the guard's own files ------------------------------------------------

// guardFileNames are the last segments a path needs to reach a file
// guardWrite protects.
var guardFileNames = set(".claude", "hooks", "guard-bash.sh", "stop-check.sh", "settings.json", "settings.local.json")

var settingsRE = regexp.MustCompile(`^settings.*\.json$`)

// guardWrite is C9 for a write to .claude/hooks or a .claude/settings*.json
// file, in any directory (the repository's, the home directory's): removing,
// moving, changing the mode of or overwriting one denies, since the hook
// that runs the guard lives there. tree is set for a command that writes
// everything under the path, which then denies on a directory that holds
// the repository's or the home directory's .claude. A path built from
// variables denies unless its static last segment rules out guard files.
func (c *checker) guardWrite(f field, tree bool) {
	if c.err != nil {
		return
	}
	hit := false
	switch {
	case f.dyn:
		if pat, ok := c.globPattern(f.word); ok {
			hit = guardPattern(pat) || (globDotDot(pat) && (tree || patMayNameGuard(pat)))
		} else {
			hit = strings.Contains(strings.ToLower(f.prefix+" "+f.suffix), ".claude") ||
				tree || mayNameGuardFile(f)
		}
	default:
		if abs, known := c.resolve(f.val); known {
			hit = guardFile(abs) || (tree && c.holdsGuardFiles(abs))
		} else {
			base := strings.ToLower(baseName(f.val))
			hit = strings.Contains(strings.ToLower(f.val), ".claude") ||
				tree || guardFileNames[base] || settingsRE.MatchString(base)
		}
	}
	if hit {
		c.deny("C9", "the guard's hook files and the Claude Code settings are Sev's to change", "")
	}
}

func mayNameGuardFile(f field) bool {
	if mayNameFile(f, guardFileNames) {
		return true
	}
	i := strings.LastIndex(f.suffix, "/")
	if i < 0 {
		return true
	}
	return settingsRE.MatchString(strings.ToLower(f.suffix[i+1:]))
}

func (c *checker) mentionsClaude() bool { return strings.Contains(strings.ToLower(c.raw), ".claude") }

// guardFile reports a path at .claude, at or under .claude/hooks, or at a
// .claude/settings*.json file.
func guardFile(abs string) bool {
	segs := splitPath(strings.ToLower(abs))
	for i, s := range segs {
		if s != ".claude" {
			continue
		}
		if i == len(segs)-1 || segs[i+1] == "hooks" || (i+1 == len(segs)-1 && settingsRE.MatchString(segs[i+1])) {
			return true
		}
	}
	return false
}

// guardPattern is guardFile for a glob pattern, including ** (globstar).
func guardPattern(pat string) bool {
	segs := splitPath(pat)
	for i, s := range segs {
		if s == "**" {
			if i == len(segs)-1 {
				return true
			}
			for _, rem := range segs[i+1:] {
				if segMayNameGuard(rem) {
					return true
				}
			}
			continue
		}
		if !segMatch(s, ".claude") {
			continue
		}
		if i == len(segs)-1 || segMatch(segs[i+1], "hooks") ||
			(i+1 == len(segs)-1 && (segMatch(segs[i+1], "settings.json") || segMatch(segs[i+1], "settings.local.json"))) {
			return true
		}
	}
	return false
}

func patMayNameGuard(pat string) bool {
	segs := splitPath(pat)
	if len(segs) == 0 {
		return true
	}
	return segMayNameGuard(segs[len(segs)-1])
}

func segMayNameGuard(seg string) bool {
	for name := range guardFileNames {
		if segMatch(seg, name) {
			return true
		}
	}
	return segMatch(seg, "settings.json") || segMatch(seg, "settings.local.json")
}

// holdsGuardFiles reports a directory that holds the home directory's or
// the current repository's .claude.
func (c *checker) holdsGuardFiles(abs string) bool {
	roots := []string{filepath.Join(c.env.home, ".claude")}
	if c.st.dirOK {
		if top, err := c.env.repo.Toplevel(c.st.dir); err == nil {
			roots = append(roots, filepath.Join(top, ".claude"))
		}
	}
	for _, r := range roots {
		if under(r, abs) {
			return true
		}
	}
	return false
}

// recursiveWrite reports a gate writer that writes whole trees: chmod -R,
// rm -r, cp -R or -a, rsync -r or -a, and ditto. chmod's -r is a mode.
func recursiveWrite(base string, args []field) bool {
	switch base {
	case "ditto":
		return true
	case "chmod", "rm", "cp", "rsync":
	default:
		return false
	}
	letters := map[string]string{"chmod": "R", "rm": "rR", "cp": "rRa", "rsync": "ra"}[base]
	for _, a := range args {
		switch {
		case a.dyn:
		case a.val == "--":
			return false
		case a.val == "--recursive" || (a.val == "--archive" && base == "rsync"):
			return true
		case strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--") && strings.ContainsAny(a.val[1:], letters):
			return true
		default:
		}
	}
	return false
}

func inPlace(base string, args []field) bool {
	for _, a := range args {
		if !a.dyn && (strings.HasPrefix(a.val, "-i") || strings.HasPrefix(a.val, "--in-place") ||
			(base == "perl" && strings.HasPrefix(a.val, "-") && !strings.HasPrefix(a.val, "--") && strings.Contains(a.val, "i"))) {
			return true
		}
	}
	return false
}

// recordWrite notes a path an earlier command writes, for G4; tree is set
// when the command writes everything under it. A glob is kept as a pattern.
// A path that is not written out counts as a write the guard cannot place
// unless its static last segment names a file that is neither a hook nor a
// git config file.
func (c *checker) recordWrite(f field, tree bool) {
	if f.dyn {
		if pat, ok := c.globPattern(f.word); ok {
			if globDotDot(pat) {
				c.writes = append(c.writes, gateWrite{unresolved: true})
				return
			}
			c.writes = append(c.writes, gateWrite{path: realPath(pat), glob: true, tree: tree})
			return
		}
		if tree || mayNameFile(f, gateFileNames) || mentionsGate(f.prefix+" "+f.suffix) {
			c.writes = append(c.writes, gateWrite{unresolved: true})
		}
		return
	}
	abs, known := c.resolve(f.val)
	if !known {
		if tree || gateFileNames[strings.ToLower(baseName(f.val))] || mentionsGate(f.val) {
			c.writes = append(c.writes, gateWrite{unresolved: true})
		}
		return
	}
	c.writes = append(c.writes, gateWrite{path: realPath(abs), tree: tree})
}

func mentionsGate(s string) bool {
	return strings.Contains(s, "githooks") || strings.Contains(s, ".git")
}

// mayNameFile reports whether a path that is not written out may end in one
// of names (lower case): true unless its last segment is static and absent
// from names.
func mayNameFile(f field, names map[string]bool) bool {
	if f.split {
		return true
	}
	i := strings.LastIndex(f.suffix, "/")
	if i < 0 {
		return true
	}
	last := strings.ToLower(f.suffix[i+1:])
	return last == "" || last == "." || last == ".." || names[last]
}

// globPattern returns the absolute pattern a word globs, every other part of
// it written out: quoted text and static expansions with their glob
// characters escaped, ~ as the home directory, and extglob patterns as *.
// ok is false when the word holds no glob or needs other runtime state.
func (c *checker) globPattern(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	glob := false
	for i, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			v := p.Value
			if i == 0 && strings.HasPrefix(v, "~") {
				if c.changed["HOME"] || (v != "~" && !strings.HasPrefix(v, "~/")) {
					return "", false
				}
				b.WriteString(escapeGlob(c.env.home))
				v = v[1:]
			}
			if globIndex(v) >= 0 {
				glob = true
			}
			b.WriteString(v)
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(escapeGlob(p.Value))
		case *syntax.ExtGlob:
			glob = true
			b.WriteByte('*')
		default:
			vals, ok := c.staticFields(&syntax.Word{Parts: []syntax.WordPart{p}})
			if !ok || len(vals) != 1 {
				return "", false
			}
			b.WriteString(escapeGlob(vals[0]))
		}
	}
	if !glob {
		return "", false
	}
	pat := b.String()
	if !strings.HasPrefix(pat, "/") {
		if !c.st.dirOK {
			return "", false
		}
		pat = c.st.dir + "/" + pat
	}
	return filepath.Clean(pat), true
}

// wildcardPattern builds an absolute path pattern from a dynamic word by
// turning each non-static part into * while preserving written-out text,
// static expansions ($HOME, $PWD) and leading ~. ok is false when the word
// starts with a dynamic part or needs an unknown current directory.
func (c *checker) wildcardPattern(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	startsDyn := false
	for i, p := range w.Parts {
		first := i == 0
		switch p := p.(type) {
		case *syntax.Lit:
			v := p.Value
			if first && strings.HasPrefix(v, "~") {
				if c.changed["HOME"] || (v != "~" && !strings.HasPrefix(v, "~/")) {
					return "", false
				}
				b.WriteString(escapeGlob(c.env.home))
				v = v[1:]
			}
			b.WriteString(v)
		case *syntax.SglQuoted:
			if p.Dollar {
				if first {
					startsDyn = true
				}
				b.WriteByte('*')
				continue
			}
			b.WriteString(escapeGlob(p.Value))
		case *syntax.DblQuoted:
			for j, dp := range p.Parts {
				subFirst := first && j == 0
				if lit, ok := dp.(*syntax.Lit); ok {
					b.WriteString(escapeGlob(lit.Value))
					continue
				}
				vals, ok := c.staticFields(&syntax.Word{Parts: []syntax.WordPart{dp}})
				if ok && len(vals) == 1 {
					b.WriteString(escapeGlob(vals[0]))
					continue
				}
				if subFirst {
					startsDyn = true
				}
				b.WriteByte('*')
			}
		case *syntax.ExtGlob:
			if first {
				startsDyn = true
			}
			b.WriteByte('*')
		default:
			vals, ok := c.staticFields(&syntax.Word{Parts: []syntax.WordPart{p}})
			if ok && len(vals) == 1 {
				b.WriteString(escapeGlob(vals[0]))
				continue
			}
			if first {
				startsDyn = true
			}
			b.WriteByte('*')
		}
	}
	pat := b.String()
	if startsDyn {
		return "", false
	}
	if !strings.HasPrefix(pat, "/") {
		if !c.st.dirOK {
			return "", false
		}
		pat = c.st.dir + "/" + pat
	}
	return filepath.Clean(pat), true
}

// wildcardCanReachSecret reports whether a dynamic file operand may reach
// ~/.communitytokens or ~/.ssh/ct_release_ed25519: true when its static
// prefix cannot be resolved outside them (including any word that starts
// with a variable, or a word that holds a variable in a relative path).
func (c *checker) wildcardCanReachSecret(w *syntax.Word, recursive bool) bool {
	pat, ok := c.wildcardPattern(w)
	if !ok {
		return true
	}
	return c.secretPattern(pat, recursive)
}

func escapeGlob(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// globDotDot reports a pattern with a glob segment that matches "..", which
// bash 3.2 lets .* match, so the path may climb out of where it starts.
func globDotDot(pat string) bool {
	for _, seg := range strings.Split(pat, "/") {
		if globIndex(seg) < 0 {
			continue
		}
		if ok, err := filepath.Match(seg, ".."); err != nil || ok {
			return true
		}
	}
	return false
}

// realPath resolves symlinks in the longest existing parent of p, so that
// /var/... and /private/var/... compare equal.
func realPath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}
