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
			c.denyf("W3", "the value in double quotes", "the value of git -c %s can split into several words", key)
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

var shortCluster = regexp.MustCompile(`^-[A-Za-z0-9]+$`)

// nFlag reports -n before the first value letter of a short cluster.
func nFlag(s, valueLetters string) bool {
	if !shortCluster.MatchString(s) {
		return false
	}
	for _, ch := range s[1:] {
		if strings.ContainsRune(valueLetters, ch) {
			return false
		}
		if ch == 'n' {
			return true
		}
	}
	return false
}

// noVerify is G3 over every static field of a hook-running subcommand.
func (c *checker) noVerify(sub string, rest []field) {
	letters, nRule := nValueLetters[sub]
	for _, f := range rest {
		if f.dyn {
			continue
		}
		if isNoVerify(f.val) || (nRule && nFlag(f.val, letters)) {
			c.denyf("G3", "the same command without the hook skip; fix what the hook reports", "git %s %s skips the hooks", sub, f.val)
			return
		}
	}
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
				c.denyf("W3", "the value in double quotes", "the value %s can split into several words", f.show())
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
	case "checkout":
		c.checkoutEffect(rest, g, "-b", "-B")
	case "switch":
		c.checkoutEffect(rest, g, "-c", "-C")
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

var checkoutFlags = set("-q", "--quiet", "-f", "--force", "-m", "--merge", "--progress", "--no-progress", "-t",
	"--track", "--no-track", "--guess", "--no-guess", "--ignore-other-worktrees", "--recurse-submodules",
	"--no-recurse-submodules")

func (c *checker) checkoutEffect(rest []field, g gitCall, newShort, newLong string) {
	var newName *field
	var operands []field
	other := false
	for i := 0; i < len(rest); i++ {
		f := rest[i]
		if f.dyn {
			operands = append(operands, f)
			continue
		}
		v := f.val
		switch {
		case v == "--":
			return // paths: the branch stays
		case v == newShort || v == newLong:
			if i+1 < len(rest) {
				newName = &rest[i+1]
				i++
			}
		case (strings.HasPrefix(v, newShort) || strings.HasPrefix(v, newLong)) && len(v) > 2 && !strings.HasPrefix(v, "--"):
			newName = &field{val: v[2:]}
		case checkoutFlags[v] || strings.HasPrefix(v, "--track="):
		case strings.HasPrefix(v, "-"):
			other = true
		default:
			operands = append(operands, f)
		}
	}
	switch {
	case newName != nil && !newName.dyn:
		c.setCur(g, newName.val)
	case newName == nil && !other && len(operands) == 1 && !operands[0].dyn && operands[0].val != "-" && !strings.HasPrefix(operands[0].val, "@{"):
		c.setCur(g, operands[0].val)
	default:
		c.moved(g)
	}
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
	cfg := filepath.Join(top, ".git", "config")
	for _, w := range c.writes {
		if w.unresolved || under(w.path, hooksDir) || samePath(w.path, cfg) {
			c.deny("G4", "an earlier command in this input writes the hooks or .git/config", "the write and the git command in separate calls, with the hooks left on")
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

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func under(p, dir string) bool {
	return samePath(p, dir) || strings.HasPrefix(strings.ToLower(filepath.Clean(p)), strings.ToLower(filepath.Clean(dir))+"/")
}
