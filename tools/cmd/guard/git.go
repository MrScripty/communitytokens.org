package main

import (
	"path/filepath"
	"regexp"
	"strings"
)

// gitCall is where one git invocation runs.
type gitCall struct {
	dir   string
	dirOK bool
}

func (c *checker) gitHere() gitCall { return gitCall{dir: c.st.dir, dirOK: c.st.dirOK} }

const pushForm = "`git push -u origin HEAD` from a feature branch"

// git applies G1 to the global options, then G2 to the subcommand.
func (c *checker) git(args []field) {
	g := c.gitHere()
	for i := 0; i < len(args) && c.err == nil; {
		a := args[i]
		if a.dyn {
			if strings.HasPrefix(a.prefix, "-c") && len(a.prefix) > 2 {
				c.gitConfigParam(a, 2)
				i++
				continue
			}
			c.denyf("W3", "", "git's global options and subcommand must be written out; %s is not", a.show())
			return
		}
		v := a.val
		switch {
		case v == "-C":
			if i+1 >= len(args) {
				return
			}
			d := args[i+1]
			switch {
			case d.dyn:
				g.dirOK = false
			case filepath.IsAbs(d.val):
				g.dir, g.dirOK = filepath.Clean(d.val), true
			default:
				g.dir = filepath.Join(g.dir, d.val)
			}
			i += 2
		case v == "-c":
			if i+1 >= len(args) {
				return
			}
			c.gitConfigParam(args[i+1], 0)
			i += 2
		case strings.HasPrefix(v, "-c") && len(v) > 2:
			c.gitConfigParam(a, 2)
			i++
		case globalFlags[v]:
			i++
		case v == "--version" || v == "-h" || v == "--help":
			return // git prints and exits
		case strings.HasPrefix(v, "-"):
			c.denyf("G1", "the global options -C, -c with a listed key, --no-pager or -P", "git %s is not on the guard's list of global options", v)
			return
		default:
			c.gitSub(v, args[i+1:], g)
			return
		}
	}
}

// gitConfigParam checks git -c KEY=VALUE (G1, E2). skip is the length of a
// glued -c.
func (c *checker) gitConfigParam(f field, skip int) {
	text := f.val
	if f.dyn {
		text = f.prefix
	}
	text = text[skip:]
	key, val, hasEq := strings.Cut(text, "=")
	if f.dyn && !hasEq {
		c.deny("G1", "a git -c key is not written out", "")
		return
	}
	switch {
	case keyListed(key, cfgKeys):
		if f.dyn && f.split {
			c.denyf("W3", splitForm(f), "the value of git -c %s can split into several words", key)
		}
	case keyListed(key, editorKeys):
		if f.dyn {
			c.denyf("E2", "", "git -c %s is set to a command that is not written out", key)
			return
		}
		if hasEq {
			c.checkCommandText(val + " .git/COMMIT_EDITMSG")
		}
	default:
		c.denyf("G1", "git -c with a key from the guard's list (user.*, color.*, commit.gpgsign and the like)", "git -c %s is not on the guard's list of config keys", key)
	}
}

// keyListed compares section and name case-insensitively and the subsection
// exactly.
func keyListed(key string, list []cfgKey) bool {
	i, j := strings.Index(key, "."), strings.LastIndex(key, ".")
	if i <= 0 || j == len(key)-1 {
		return false
	}
	section, name, sub := strings.ToLower(key[:i]), strings.ToLower(key[j+1:]), ""
	if i < j {
		sub = key[i+1 : j]
	}
	for _, k := range list {
		if k.section != section || (k.name != "*" && k.name != name) {
			continue
		}
		if k.sub == "*" || k.sub == sub {
			return true
		}
	}
	return false
}

// gitSub applies G2: push, config, Tier H or Tier F.
func (c *checker) gitSub(sub string, rest []field, g gitCall) {
	if len(rest) == 1 && !rest[0].dyn && (rest[0].val == "--help" || rest[0].val == "-h") {
		return
	}
	switch {
	case sub == "push":
		c.pushCmd(rest, g)
	case sub == "config":
		c.configCmd(rest, g)
	case tierH[sub]:
		c.tierH(sub, rest, g)
	case tierF[sub]:
		c.tierF(sub, rest, g)
	default:
		c.denyf("G2", "", "git %s is not on the guard's list of git subcommands (aliases included)", sub)
	}
}

// isNoVerify matches --no-verify and every abbreviation git accepts.
func isNoVerify(s string) bool { return len(s) >= 6 && strings.HasPrefix("--no-verify", s) }

// nFlag reports -n before the first value letter of a short cluster. git
// reads what follows a value letter as that option's value, so -nm'fix: x'
// is -n -m 'fix: x' whatever the value holds; the walk stops at a value
// letter or at a character git would refuse as a switch.
func nFlag(s, valueLetters string) bool {
	if len(s) < 2 || s[0] != '-' || s[1] == '-' {
		return false
	}
	for i := 1; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == 'n':
			return true
		case strings.IndexByte(valueLetters, ch) >= 0 || !isAlnum(ch):
			return false
		default:
		}
	}
	return false
}

func isAlnum(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9'
}

var shortCluster = regexp.MustCompile(`^-[A-Za-z0-9]+$`)

// noVerify is G3 over every field of a hook-running subcommand: a static
// field whole, a dynamic one by the static text it starts with. In an
// option position the -n walk reads past the first value letter's glued
// value; an option's separate value and a word after -- deny only as a
// whole short cluster, since git does not read them as options.
func (c *checker) noVerify(sub string, rest []field) {
	letters, nRule := nValueLetters[sub]
	t := tierHValues[sub]
	value, afterDD := false, false
	for _, f := range rest {
		text := f.val
		if f.dyn {
			text = f.prefix
		}
		optPos := !value && !afterDD
		hit := isNoVerify(text)
		if nRule && !hit {
			switch {
			case optPos:
				hit = nFlag(text, letters)
			case !f.dyn:
				hit = shortCluster.MatchString(text) && nFlag(text, letters)
			default:
			}
		}
		if hit {
			c.denyf("G3", "the same command without the hook skip; fix what the hook reports", "git %s %s skips the hooks", sub, f.show())
			return
		}
		value = false
		if !optPos || f.dyn {
			continue
		}
		switch {
		case text == "--":
			afterDD = true
		case strings.HasPrefix(text, "--"):
			name, _, hasEq := strings.Cut(text, "=")
			value = !hasEq && t.long[name] == required
		case len(text) > 1 && text[0] == '-':
			value = takesNext(text, t)
		default:
		}
	}
}

// takesNext reports a short cluster whose first value letter needs a value
// and ends the cluster, so the next field is that value.
func takesNext(cluster string, t optTable) bool {
	for k := 1; k < len(cluster); k++ {
		if kind := t.short[cluster[k]]; kind != noValue {
			return kind == required && k+1 == len(cluster)
		}
	}
	return false
}

func isPrefixOf(name, full string, minLen int) bool {
	return len(name) >= minLen && strings.HasPrefix(full, name)
}

// tierH checks commit, merge, pull, rebase, am, cherry-pick and revert.
func (c *checker) tierH(sub string, rest []field, g gitCall) {
	if hooked[sub] {
		c.noVerify(sub, rest)
	}
	t := tierHValues[sub]
	expect := noValue // the next field is an option's value
	execValue := false
	var operands []field
	afterDD := false
	for _, f := range rest {
		if c.err != nil {
			return
		}
		if afterDD {
			operands = append(operands, f)
			continue
		}
		if expect != noValue {
			expect = noValue
			if execValue {
				execValue = false
				c.rebaseExec(f)
				continue
			}
			if f.dyn && f.split {
				c.denyf("W3", splitForm(f), "the value %s can split into several words", f.show())
			}
			continue
		}
		if f.dyn {
			c.dynamicHArg(sub, f, t)
			if !strings.HasPrefix(f.prefix, "-") {
				operands = append(operands, f)
			}
			continue
		}
		v := f.val
		switch {
		case v == "--":
			afterDD = true
		case strings.HasPrefix(v, "--"):
			name, val, hasEq := strings.Cut(v, "=")
			switch {
			case sub == "rebase" && isPrefixOf(name, "--exec", 4):
				if hasEq {
					c.rebaseExec(field{val: val})
				} else {
					expect, execValue = required, true
				}
			case sub == "pull" && isPrefixOf(name, "--upload-pack", 5):
				c.deny("G2", "git pull --upload-pack runs a command the guard cannot check", "")
			case t.long[name] == required && !hasEq:
				expect = required
			default:
			}
		case len(v) > 1 && v[0] == '-':
			for k := 1; k < len(v); k++ {
				kind := t.short[v[k]]
				if kind == noValue {
					continue
				}
				if sub == "rebase" && v[k] == 'x' {
					if k+1 < len(v) {
						c.rebaseExec(field{val: v[k+1:]})
					} else {
						expect, execValue = required, true
					}
				} else if kind == required && k+1 == len(v) {
					expect = required
				}
				break
			}
		default:
			operands = append(operands, f)
		}
	}
	if expect != noValue && execValue {
		return // rebase -x with no value: git refuses
	}
	if c.err != nil {
		return
	}
	if sub == "rebase" {
		c.rebaseEffect(rest, operands, g)
	}
	c.hooksOn(g)
	if sub == "am" && !hasAny(rest, "--quit") && !hasPrefixAny(rest, "--show-current-patch") {
		// The patches can change any file, the hooks included, for the
		// commands after it.
		c.writes = append(c.writes, gateWrite{unresolved: true})
	}
}

// dynamicHArg is W3 for a Tier H field that is not written out.
func (c *checker) dynamicHArg(sub string, f field, t optTable) {
	p := f.prefix
	switch {
	case strings.HasPrefix(p, "--"):
		name, _, hasEq := strings.Cut(p, "=")
		if sub == "rebase" && isPrefixOf(name, "--exec", 4) {
			c.deny("W3", "git rebase --exec runs a command that is not written out", "the command written out in single quotes")
			return
		}
		if hasEq && t.long[name] != noValue && !f.split {
			return
		}
	case len(p) > 1 && p[0] == '-':
		for k := 1; k < len(p); k++ {
			if t.short[p[k]] == noValue {
				continue
			}
			if sub == "rebase" && p[k] == 'x' {
				c.deny("W3", "git rebase -x runs a command that is not written out", "the command written out in single quotes")
				return
			}
			if !f.split {
				return
			}
			break
		}
	case p != "" && p[0] != '-' && !f.split:
		return // an operand with a written-out start, such as src/"$F"
	default:
	}
	c.denyf("W3", "the word written out, or after --", "git %s has %s where only an option value, an operand with a written-out start, or a word after -- may hold a variable", sub, f.show())
}

func (c *checker) rebaseExec(f field) {
	if f.dyn {
		c.deny("W3", "git rebase --exec runs a command that is not written out", "the command written out in single quotes")
		return
	}
	// The command runs during the rebase, with HEAD detached.
	c.later(func() { c.parse(f.val) })
}

// --- Tier F -----------------------------------------------------------------

// tierFDenied are options that make a Tier F subcommand run a command.
var tierFDenied = map[string][]string{
	"archive":   {"--remote", "--exec"},
	"clone":     {"--upload-pack"},
	"fetch":     {"--upload-pack"},
	"ls-remote": {"--upload-pack", "--exec"},
}

func (c *checker) tierF(sub string, rest []field, g gitCall) {
	if denied, ok := tierFDenied[sub]; ok {
		for _, f := range rest {
			if f.dyn {
				if f.split || f.prefix == "" || strings.HasPrefix(f.prefix, "-") {
					c.denyf("W3", "", "git %s has an option that is not written out; it could run a command", sub)
					return
				}
				continue
			}
			if f.val == "--" {
				break
			}
			name, _, _ := strings.Cut(f.val, "=")
			for _, d := range denied {
				if isPrefixOf(name, d, 3) {
					c.denyf("G2", "", "git %s %s runs a command the guard cannot check", sub, d)
					return
				}
			}
			if sub == "clone" && strings.HasPrefix(f.val, "-") && !strings.HasPrefix(f.val, "--") && strings.Contains(f.val, "u") {
				c.deny("G2", "git clone -u runs a command the guard cannot check", "")
				return
			}
		}
	}
	switch sub {
	case "submodule", "bisect":
		op := firstOperand(rest)
		if op == nil {
			break
		}
		if op.dyn {
			c.denyf("W3", "", "git %s's subcommand is not written out", sub)
			return
		}
		if sub == "submodule" && op.val == "foreach" {
			c.deny("G2", "git submodule foreach runs commands the guard cannot check", "")
			return
		}
		if sub == "bisect" {
			if op.val == "run" {
				for i := range rest {
					if &rest[i] == op {
						c.subshell(func() { c.exec(rest[i+1:], nil) })
						break
					}
				}
			}
			c.moved(g)
		}
	case "grep":
		for _, f := range rest {
			if f.dyn && (strings.HasPrefix(f.prefix, "-O") || strings.HasPrefix(f.prefix, "--open")) {
				c.deny("W3", "git grep -O runs a pager command that is not written out", "")
				return
			}
			if f.dyn || f.val == "--" {
				continue
			}
			name, val, hasEq := strings.Cut(f.val, "=")
			switch {
			case strings.HasPrefix(f.val, "-O") && len(f.val) > 2:
				c.checkCommandText(f.val[2:] + " FILE")
			case isPrefixOf(name, "--open-files-in-pager", 4) && hasEq:
				c.checkCommandText(val + " FILE")
			default:
			}
		}
	case "checkout", "switch":
		c.checkoutEffect(sub, rest, g)
	case "rm", "mv", "update-index", "restore", "stash", "apply", "reset", "sparse-checkout", "read-tree":
		c.gitWrites(sub, rest, g)
	case "branch":
		c.branchEffect(rest, g)
	case "symbolic-ref", "update-ref":
		c.moved(g)
	case "remote":
		if op := firstOperand(rest); op != nil && (op.dyn || !set("show", "get-url")[op.val]) {
			c.moved(g)
		}
	default:
	}
}

func firstOperand(rest []field) *field {
	for i := range rest {
		if rest[i].dyn || !strings.HasPrefix(rest[i].val, "-") {
			return &rest[i]
		}
	}
	return nil
}

// --- G8 branch state ------------------------------------------------------------

func (c *checker) repoKey(dir string) string {
	if top, err := c.env.repo.Toplevel(dir); err == nil {
		return "top:" + top
	}
	return "dir:" + filepath.Clean(dir)
}

func (c *checker) setCur(g gitCall, name string) {
	if !g.dirOK {
		c.st.curLost = true
		return
	}
	c.st.cur[c.repoKey(g.dir)] = curEntry{name: name, known: true}
}

func (c *checker) moved(g gitCall) {
	if !g.dirOK {
		c.st.curLost = true
		return
	}
	c.st.cur[c.repoKey(g.dir)] = curEntry{}
}

// currentBranch returns the branch HEAD names where g runs. fromInput is
// set when an earlier command in the input set it.
func (c *checker) currentBranch(g gitCall) (name string, fromInput, ok bool) {
	if !g.dirOK || c.st.curLost || c.fnDepth > 0 {
		return "", false, false
	}
	if e, set := c.st.cur[c.repoKey(g.dir)]; set {
		return e.name, true, e.known
	}
	b, err := c.env.repo.Branch(g.dir)
	if err != nil || b == "" {
		return "", false, false
	}
	return b, false, true
}

var (
	checkoutFlags = set("-q", "--quiet", "-f", "--force", "-m", "--merge", "--progress", "--no-progress", "-t",
		"--track", "--no-track", "--guess", "--no-guess", "--ignore-other-worktrees", "--recurse-submodules",
		"--no-recurse-submodules", "--discard-changes")
	// checkoutPathOpts make git checkout restore paths, never switch.
	checkoutPathOpts = set("-p", "--patch", "--ours", "--theirs", "--overlay", "--no-overlay",
		"--pathspec-file-nul", "--ignore-skip-worktree-bits")
)

// checkoutEffect is G8 for git checkout and git switch, and G4 for the paths
// checkout restores. switch takes a branch; checkout switches only to a
// branch the reader sees or one it creates with -b or -B, restores paths
// otherwise, and leaves the branch unknown when it cannot tell which.
func (c *checker) checkoutEffect(sub string, rest []field, g gitCall) {
	newShort, newLong := "-b", "-B"
	if sub == "switch" {
		newShort, newLong = "-c", "-C"
	}
	var newName *field
	var pre, post []field // operands before and after --
	dd, other, pathMode := false, false, false
	for i := 0; i < len(rest); i++ {
		f := rest[i]
		if dd {
			post = append(post, f)
			continue
		}
		if f.dyn {
			if strings.HasPrefix(f.prefix, "-") {
				other = true
			} else {
				pre = append(pre, f)
			}
			continue
		}
		v := f.val
		switch {
		case v == "--":
			dd = true
		case v == newShort || v == newLong:
			if i+1 < len(rest) {
				newName = &rest[i+1]
				i++
			}
		case (strings.HasPrefix(v, newShort) || strings.HasPrefix(v, newLong)) && len(v) > 2 && !strings.HasPrefix(v, "--"):
			newName = &field{val: v[2:]}
		case checkoutFlags[v] || strings.HasPrefix(v, "--track=") || strings.HasPrefix(v, "--conflict="):
		case sub == "checkout" && (checkoutPathOpts[v] || strings.HasPrefix(v, "--pathspec-from-file")):
			pathMode = true
			if strings.HasPrefix(v, "--pathspec-from-file") {
				c.writes = append(c.writes, gateWrite{unresolved: true})
			}
		case strings.HasPrefix(v, "-"):
			other = true
		default:
			pre = append(pre, f)
		}
	}
	switch {
	case newName != nil:
		if newName.dyn || other || pathMode || len(pre) > 1 || len(post) > 0 {
			c.moved(g)
			return
		}
		c.setCur(g, newName.val)
	case sub == "switch":
		ops := append(append([]field(nil), pre...), post...)
		switch {
		case other || len(ops) > 1 || len(ops) == 1 && (ops[0].dyn || ops[0].val == "-" || strings.HasPrefix(ops[0].val, "@{")):
			c.moved(g)
		case len(ops) == 1:
			c.setCur(g, ops[0].val) // switch succeeds only onto that branch
		default:
		}
	case dd:
		switch {
		case len(pre) == 0: // git checkout -- <paths>: from the index
			c.gitPaths(g, post, false)
		case len(pre) == 1 && len(post) > 0: // git checkout <rev> -- <paths>
			c.gitPaths(g, post, !isHeadRev(pre[0]))
		case len(pre) == 1 && !other && !pathMode: // git checkout <name> --
			c.checkoutSwitch(pre[0], g)
			return
		default:
			c.moved(g)
			return
		}
		if other {
			c.moved(g)
		}
	case pathMode || len(pre) > 1: // git checkout --ours <paths>, git checkout <rev> <paths>
		if len(pre) > 1 {
			c.gitPaths(g, pre[1:], !isHeadRev(pre[0]))
		}
		c.gitPaths(g, pre[:min(1, len(pre))], false)
		if other {
			c.moved(g)
		}
	case len(pre) == 0:
		if other {
			c.moved(g)
		}
	default: // one operand
		x := pre[0]
		switch {
		case other || x.dyn || x.val == "-" || strings.HasPrefix(x.val, "@{"):
			c.gitPaths(g, pre, false)
			c.moved(g)
		case certainlyPath(x.val):
			c.gitPaths(g, pre, false)
		default:
			c.gitPaths(g, pre, false)
			c.checkoutSwitch(x, g)
		}
	}
}

// checkoutSwitch sets cur to a branch the reader sees; any other name may
// be a tag, a commit, a remote branch or a path, so the branch is unknown.
func (c *checker) checkoutSwitch(x field, g gitCall) {
	if g.dirOK && !x.dyn {
		if ok, err := c.env.repo.LocalBranch(g.dir, x.val); err == nil && ok {
			c.setCur(g, x.val)
			return
		}
	}
	c.moved(g)
}

func isHeadRev(f field) bool { return !f.dyn && (f.val == "HEAD" || f.val == "@") }

// certainlyPath reports an operand that cannot name a branch or a commit:
// git check-ref-format refuses it and it holds none of git's revision
// operators.
func certainlyPath(s string) bool {
	return !refNameOK(s) && !strings.ContainsAny(s, "^~:@")
}

// refNameOK applies git check-ref-format's rules to a branch name.
func refNameOK(s string) bool {
	if s == "" || s == "@" || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "/") ||
		strings.HasSuffix(s, ".") || strings.Contains(s, "..") || strings.Contains(s, "//") || strings.Contains(s, "@{") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(s, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// --- G4 gate writes through git ---------------------------------------------------

// gitWrites records the work-tree writes of git rm, mv, update-index,
// restore, stash, apply, reset, sparse-checkout and read-tree (G4). A path a
// command names counts when it is or holds a hook or .git/config; a command
// whose files the guard cannot list counts as an unresolved write.
func (c *checker) gitWrites(sub string, rest []field, g gitCall) {
	unresolved := func() { c.writes = append(c.writes, gateWrite{unresolved: true}) }
	if hasPrefixAny(rest, "--pathspec-from-file") {
		unresolved()
		return
	}
	switch sub {
	case "rm":
		if !hasAny(rest, "--cached") {
			c.gitPaths(g, nonOptions(rest), true)
		}
	case "mv":
		c.gitPaths(g, nonOptions(rest), true)
	case "update-index":
		if hasAny(rest, "--stdin", "--index-info") {
			unresolved()
			return
		}
		c.gitPaths(g, nonOptions(rest), false)
	case "restore":
		c.restoreWrites(rest, g)
	case "stash":
		c.stashWrites(rest, g)
	case "apply":
		if hasAny(rest, "--apply") || !hasAny(rest, "--check", "--stat", "--numstat", "--summary", "--cached") {
			unresolved()
		}
	case "reset":
		if !hasAny(rest, "--hard", "--merge", "--keep") {
			return
		}
		for _, f := range rest {
			if !f.dyn && f.val == "--" {
				break
			}
			if f.dyn || !strings.HasPrefix(f.val, "-") {
				if !isHeadRev(f) {
					unresolved() // the work tree becomes another revision's
				}
				return
			}
		}
	case "sparse-checkout":
		if op := firstOperand(rest); op != nil && (op.dyn || !set("list", "check-rules")[op.val]) {
			unresolved()
		}
	case "read-tree":
		if hasPrefixAny(rest, "-u") || hasAny(rest, "--reset") {
			unresolved()
		}
	default:
	}
}

func (c *checker) restoreWrites(rest []field, g gitCall) {
	source := ""
	staged, worktree := false, false
	var paths []field
	for i := 0; i < len(rest); i++ {
		f := rest[i]
		v := f.val
		switch {
		case f.dyn:
			if strings.HasPrefix(f.prefix, "-s") || strings.HasPrefix(f.prefix, "--source") || strings.HasPrefix(f.prefix, "--sou") {
				source = "?"
				continue
			}
			paths = append(paths, f)
		case v == "--":
			paths = append(paths, rest[i+1:]...)
			i = len(rest)
		case v == "-s" || v == "--source":
			if i+1 < len(rest) {
				source = rest[i+1].show()
				i++
			}
		case strings.HasPrefix(v, "--source="):
			source = strings.TrimPrefix(v, "--source=")
		case strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "--"):
			for k := 1; k < len(v); k++ {
				switch v[k] {
				case 'S':
					staged = true
				case 'W':
					worktree = true
				case 's':
					source = v[k+1:]
					if source == "" && i+1 < len(rest) {
						source = rest[i+1].show()
						i++
					}
					k = len(v)
				default:
				}
			}
		case v == "--staged":
			staged = true
		case v == "--worktree":
			worktree = true
		case strings.HasPrefix(v, "-"):
		default:
			paths = append(paths, f)
		}
	}
	if staged && !worktree {
		return // the index only
	}
	c.gitPaths(g, paths, source != "" && source != "HEAD" && source != "@")
}

func (c *checker) stashWrites(rest []field, g gitCall) {
	var paths []field
	sub := ""
	for i, f := range rest {
		switch {
		case !f.dyn && f.val == "--":
			paths = append(paths, rest[i+1:]...)
			c.gitPaths(g, paths, false)
			return
		case !f.dyn && strings.HasPrefix(f.val, "-"):
		case sub == "" && !f.dyn:
			sub = f.val
			if sub == "branch" {
				c.moved(g) // git stash branch checks out a new branch
			}
			if sub != "push" {
				return // save takes a message; the other subcommands no paths
			}
		default:
			paths = append(paths, f)
		}
	}
	c.gitPaths(g, paths, false)
}

// gitPaths records pathspecs a git command writes, relative to where it
// runs. tree is set when the command restores them from another revision,
// so that a directory above the hooks counts as well.
func (c *checker) gitPaths(g gitCall, paths []field, tree bool) {
	for _, f := range paths {
		c.gitGuardPath(g, f)
		if c.err != nil {
			return
		}
		if f.dyn {
			if tree || !g.dirOK || g.dir != c.st.dir || !c.st.dirOK {
				c.writes = append(c.writes, gateWrite{unresolved: true})
			} else {
				c.recordWrite(f, false)
			}
			continue
		}
		p := f.val
		mentions := strings.Contains(p, "githooks") || strings.Contains(p, ".git/") || strings.HasSuffix(p, ".git")
		switch {
		case strings.HasPrefix(p, ":"): // pathspec magic: :(top), :(glob), :/
			if mentions || tree {
				c.writes = append(c.writes, gateWrite{unresolved: true})
			}
		case !filepath.IsAbs(p) && !g.dirOK:
			if mentions || tree {
				c.writes = append(c.writes, gateWrite{unresolved: true})
			}
		default:
			abs := p
			if !filepath.IsAbs(p) {
				abs = filepath.Join(g.dir, p)
			}
			c.writes = append(c.writes, gateWrite{path: realPath(abs), tree: tree, glob: globIndex(p) >= 0})
		}
	}
}

// gitGuardPath is C9's guardWrite for a pathspec: relative to where git
// runs, with pathspec magic and globs, whose * matches / too.
func (c *checker) gitGuardPath(g gitCall, f field) {
	if f.dyn {
		c.guardWrite(f, false)
		return
	}
	p := f.val
	hit := false
	switch {
	case strings.HasPrefix(p, ":") || (!filepath.IsAbs(p) && !g.dirOK):
		hit = strings.Contains(strings.ToLower(p), ".claude")
	default:
		abs := p
		if !filepath.IsAbs(p) {
			abs = filepath.Join(g.dir, p)
		}
		hit = guardFile(abs)
		if top, err := c.env.repo.Toplevel(g.dir); err == nil && globIndex(p) >= 0 {
			claude := filepath.Join(top, ".claude")
			for _, t := range []string{claude, filepath.Join(claude, "hooks", "guard-bash.sh"), filepath.Join(claude, "hooks", "stop-check.sh"),
				filepath.Join(claude, "settings.json"), filepath.Join(claude, "settings.local.json")} {
				hit = hit || globMatch(abs, t)
			}
		}
	}
	if hit {
		c.deny("C9", "the guard's hook files and the Claude Code settings are Sev's to change", "")
	}
}

// globMatch reports whether a pathspec glob matches p. In a pathspec * and
// ? match / too, and a match on a directory covers what it holds.
func globMatch(pattern, p string) bool {
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(pattern); i++ {
		switch ch := pattern[i]; ch {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			j := strings.IndexByte(pattern[i+1:], ']')
			if j < 0 {
				b.WriteString(`\[`)
				continue
			}
			class := pattern[i+1 : i+1+j]
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i += j + 1
		case '\\':
			if i+1 < len(pattern) {
				i++
				b.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	b.WriteString("(/.*)?$")
	re, err := regexp.Compile(b.String())
	return err != nil || re.MatchString(p)
}

func nonOptions(rest []field) []field {
	var out []field
	afterDD := false
	for _, f := range rest {
		switch {
		case afterDD || f.dyn:
			out = append(out, f)
		case f.val == "--":
			afterDD = true
		case !strings.HasPrefix(f.val, "-"):
			out = append(out, f)
		default:
		}
	}
	return out
}

func hasAny(rest []field, words ...string) bool {
	for _, f := range rest {
		if f.dyn {
			continue
		}
		if f.val == "--" {
			return false
		}
		for _, w := range words {
			if f.val == w {
				return true
			}
		}
	}
	return false
}

func hasPrefixAny(rest []field, prefixes ...string) bool {
	for _, f := range rest {
		if f.dyn {
			continue
		}
		if f.val == "--" {
			return false
		}
		for _, p := range prefixes {
			if strings.HasPrefix(f.val, p) {
				return true
			}
		}
	}
	return false
}

func (c *checker) branchEffect(rest []field, g gitCall) {
	rename, mover := false, false
	var operands []field
	for _, f := range rest {
		if f.dyn {
			operands = append(operands, f)
			continue
		}
		v := f.val
		switch {
		case v == "-m" || v == "-M" || v == "--move":
			rename = true
		case v == "-c" || v == "-C" || v == "--copy" || v == "-f" || v == "--force" || v == "-u" ||
			v == "--unset-upstream" || strings.HasPrefix(v, "--set-upstream-to") || strings.HasPrefix(v, "-u"):
			mover = true
		case strings.HasPrefix(v, "--"):
		case strings.HasPrefix(v, "-"):
			if strings.ContainsAny(v, "mM") {
				rename = true
			}
			if strings.ContainsAny(v, "cCfu") {
				mover = true
			}
		default:
			operands = append(operands, f)
		}
	}
	switch {
	case mover:
		c.moved(g)
	case rename:
		for _, o := range operands {
			if o.dyn {
				c.moved(g)
				return
			}
		}
		switch len(operands) {
		case 1:
			c.setCur(g, operands[0].val)
		case 2:
			cur, _, ok := c.currentBranch(g)
			switch {
			case !ok:
				c.moved(g)
			case cur == operands[0].val:
				c.setCur(g, operands[1].val)
			default:
			}
		default:
			c.moved(g)
		}
	default:
	}
}

func (c *checker) rebaseEffect(rest, operands []field, g gitCall) {
	for _, f := range rest {
		if !f.dyn && (f.val == "--continue" || f.val == "--abort" || f.val == "--quit" || f.val == "--skip") {
			c.moved(g)
			return
		}
	}
	if len(operands) == 2 {
		if operands[1].dyn {
			c.moved(g)
			return
		}
		c.setCur(g, operands[1].val)
	}
}

// --- G4 hooks on ------------------------------------------------------------------

var hookNames = []string{"pre-commit", "commit-msg", "pre-push"}

// hooksOn is G4: before a hook-running command in a repository that ships
// .githooks, the hooks must be on and no earlier command may have written
// them or .git/config.
func (c *checker) hooksOn(g gitCall) {
	if c.err != nil {
		return
	}
	const fix = "`git config core.hooksPath .githooks` and `chmod +x .githooks/*` in their own call"
	if !g.dirOK {
		c.deny("G4", "the directory this git command runs in is not written out, so the guard cannot check its hooks", "cd to a written-out path, or git -C with one")
		return
	}
	top, err := c.env.repo.Toplevel(g.dir)
	if err != nil {
		return
	}
	hooksDir := filepath.Join(top, ".githooks")
	if st, err := c.env.stat(hooksDir); err != nil || !st.IsDir() {
		return
	}
	cfgs := c.configFiles(g.dir, top)
	for _, w := range c.writes {
		if w.unresolved || w.hits(hooksDir, cfgs) {
			c.deny("G4", "an earlier command in this input writes, or may write, the hooks or the git config", "the write and the git command in separate calls, with the hooks left on")
			return
		}
	}
	hp, err := c.env.repo.HooksPath(g.dir)
	if err != nil || (filepath.Clean(hp) != ".githooks" && !samePath(filepath.Clean(hp), hooksDir)) {
		c.denyf("G4", fix, "core.hooksPath is %q, not .githooks, so the hooks are off", hp)
		return
	}
	for _, h := range hookNames {
		st, err := c.env.stat(filepath.Join(hooksDir, h))
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			c.denyf("G4", fix, ".githooks/%s is missing or not executable, so git would skip it", h)
			return
		}
	}
}

// configFiles are the files that decide where git looks for hooks: the
// .git entry at the top (a file naming the git directory in a linked
// worktree), the config in the common directory, which a linked worktree
// shares with its main checkout, and the worktree's config.worktree and
// commondir files.
func (c *checker) configFiles(dir, top string) []string {
	out := []string{filepath.Join(top, ".git"), filepath.Join(top, ".git", "config")}
	gitDir, common, err := c.env.repo.GitDirs(dir)
	if err != nil {
		return out
	}
	return append(out, filepath.Join(common, "config"), filepath.Join(common, "config.worktree"),
		filepath.Join(gitDir, "config.worktree"), filepath.Join(gitDir, "commondir"))
}

// gateFileNames are the last path segments a write must have to reach the
// hooks or a config file in configFiles.
var gateFileNames = set(".githooks", "pre-commit", "commit-msg", "pre-push", "config", "config.worktree", "commondir", ".git")

// hits reports whether a recorded write reaches the hooks or a git config
// file: a path at or under them, a glob that matches them, or, for a tree
// write, a directory that holds them.
func (w gateWrite) hits(hooksDir string, cfgs []string) bool {
	if w.glob {
		targets := []string{hooksDir}
		for _, h := range hookNames {
			targets = append(targets, filepath.Join(hooksDir, h))
		}
		for _, cfg := range cfgs {
			targets = append(targets, cfg, filepath.Dir(cfg))
		}
		for _, p := range targets {
			if globMatch(w.path, p) {
				return true
			}
		}
		return false
	}
	if under(w.path, hooksDir) || (w.tree && under(hooksDir, w.path)) {
		return true
	}
	for _, cfg := range cfgs {
		if samePath(w.path, cfg) || (w.tree && under(cfg, w.path)) {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func under(p, dir string) bool {
	return samePath(p, dir) || strings.HasPrefix(strings.ToLower(filepath.Clean(p)), strings.ToLower(filepath.Clean(dir))+"/")
}
