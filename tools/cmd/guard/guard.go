package main

import (
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const maxDepth = 6

// arg is one shell word. A word that holds a parameter expansion, command
// substitution, process substitution, arithmetic or glob has dyn set: its
// value is unknown until the shell runs it. prefix is the literal text the
// word starts with.
type arg struct {
	val    string
	dyn    bool
	prefix string
}

type stmtInfo struct {
	piped       bool
	stdinRedir  bool
	parentStdin bool
}

type denial struct{ reason string }

func (d denial) Error() string { return d.reason }

// checker walks parsed commands. dir is the directory the next git command
// runs in when it is known; dirUnknown is set after a cd it cannot follow.
type checker struct {
	dir        string
	dirUnknown bool
	stdin      bool
	branchOf   func(dir string) string
	depth      int
	err        *denial
}

func (c *checker) deny(format string, a ...any) {
	if c.err == nil {
		c.err = &denial{reason: fmt.Sprintf(format, a...)}
	}
}

// decide reports why command must not run, or "" when it may.
func decide(command, cwd string, branchOf func(string) string) string {
	c := &checker{dir: cwd, branchOf: branchOf}
	c.parse(command)
	if c.err != nil {
		return c.err.reason
	}
	return ""
}

func (c *checker) parse(src string) {
	if c.depth >= maxDepth {
		c.deny("shell commands nest too deeply to check")
		return
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		c.deny("the command could not be parsed as bash: %v", err)
		return
	}
	c.depth++
	c.walk(file)
	c.depth--
}

func (c *checker) walk(file *syntax.File) {
	info := map[*syntax.CallExpr]stmtInfo{}
	syntax.Walk(file, func(n syntax.Node) bool {
		if c.err != nil {
			return false
		}
		switch n := n.(type) {
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe || n.Op == syntax.PipeAll {
				if call, ok := n.Y.Cmd.(*syntax.CallExpr); ok {
					si := info[call]
					si.piped = true
					info[call] = si
				}
			}
		case *syntax.Stmt:
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				si := info[call]
				for _, r := range n.Redirs {
					switch r.Op {
					case syntax.RdrIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
						si.stdinRedir = true
					default:
					}
				}
				info[call] = si
			}
		case *syntax.DeclClause:
			for _, as := range n.Args {
				c.checkAssign(as)
			}
		case *syntax.CallExpr:
			for _, as := range n.Assigns {
				c.checkAssign(as)
			}
			si := info[n]
			si.parentStdin = c.stdin
			c.command(toArgs(n.Args), si)
		default:
		}
		return c.err == nil
	})
}

// --- words ------------------------------------------------------------

func toArgs(words []*syntax.Word) []arg {
	out := make([]arg, len(words))
	for i, w := range words {
		out[i] = toArg(w)
	}
	return out
}

func toArg(w *syntax.Word) arg {
	var sb strings.Builder
	prefix := ""
	static := true
	for _, p := range w.Parts {
		if !evalPart(&sb, p, false) {
			static = false
			break
		}
	}
	if static {
		return arg{val: sb.String(), prefix: sb.String()}
	}
	// The literal leading part, for options that carry a value glued on.
	sb.Reset()
	for _, p := range w.Parts {
		if !evalPart(&sb, p, false) {
			break
		}
	}
	prefix = sb.String()
	return arg{dyn: true, prefix: prefix}
}

func evalPart(sb *strings.Builder, p syntax.WordPart, quoted bool) bool {
	switch p := p.(type) {
	case *syntax.Lit:
		return evalLit(sb, p.Value, quoted)
	case *syntax.SglQuoted:
		if p.Dollar {
			sb.WriteString(ansiC(p.Value))
		} else {
			sb.WriteString(p.Value)
		}
		return true
	case *syntax.DblQuoted:
		if p.Dollar {
			return false
		}
		for _, q := range p.Parts {
			if !evalPart(sb, q, true) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func evalLit(sb *strings.Builder, v string, quoted bool) bool {
	for i := 0; i < len(v); i++ {
		ch := v[i]
		if ch == '\\' && i+1 < len(v) {
			next := v[i+1]
			if quoted && !strings.ContainsRune("$`\"\\\n", rune(next)) {
				sb.WriteByte(ch)
				continue
			}
			i++
			if next != '\n' {
				sb.WriteByte(next)
			}
			continue
		}
		if !quoted && strings.ContainsRune("*?[{", rune(ch)) {
			return false
		}
		sb.WriteByte(ch)
	}
	return true
}

// ansiC decodes the body of a $'...' string.
func ansiC(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			sb.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			sb.WriteByte('\n')
		case 't':
			sb.WriteByte('\t')
		case 'r':
			sb.WriteByte('\r')
		case 'a':
			sb.WriteByte(7)
		case 'b':
			sb.WriteByte(8)
		case 'e', 'E':
			sb.WriteByte(27)
		case 'f':
			sb.WriteByte(12)
		case 'v':
			sb.WriteByte(11)
		case 'x':
			j := i + 1
			for j < len(s) && j < i+3 && isHex(s[j]) {
				j++
			}
			sb.WriteByte(parseNum(s[i+1:j], 16))
			i = j - 1
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
				j++
			}
			sb.WriteByte(parseNum(s[i:j], 8))
			i = j - 1
		default:
			sb.WriteByte(s[i])
		}
	}
	return sb.String()
}

func isHex(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

func parseNum(s string, base int) byte {
	n := 0
	for i := 0; i < len(s); i++ {
		d := int(s[i] - '0')
		if s[i] >= 'a' {
			d = int(s[i]-'a') + 10
		} else if s[i] >= 'A' {
			d = int(s[i]-'A') + 10
		}
		n = n*base + d
	}
	return byte(n)
}

// --- environment ---------------------------------------------------------

func (c *checker) checkAssign(as *syntax.Assign) {
	if as.Name == nil || as.Value == nil {
		return
	}
	c.checkEnv(as.Name.Value, toArg(as.Value))
}

func (c *checker) checkEnv(name string, v arg) {
	if !strings.HasPrefix(name, "GIT_CONFIG") {
		return
	}
	switch {
	case v.dyn && (strings.HasPrefix(name, "GIT_CONFIG_KEY") || name == "GIT_CONFIG_PARAMETERS"):
		c.deny("%s is set from an unexpanded value; git config through the environment can turn the hooks off", name)
	case strings.Contains(strings.ToLower(v.val), "hookspath"):
		c.deny("setting core.hooksPath through %s would turn the git hooks off", name)
	case strings.Contains(strings.ToLower(v.val), "alias."):
		c.deny("defining a git alias through %s is not allowed", name)
	default:
	}
}

func isAssignWord(a arg) (string, string, bool) {
	if a.dyn {
		name, _, ok := strings.Cut(a.prefix, "=")
		if ok && validName(name) {
			return name, "", true
		}
		return "", "", false
	}
	name, val, ok := strings.Cut(a.val, "=")
	if ok && validName(name) {
		return name, val, true
	}
	return "", "", false
}

var nameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validName(s string) bool { return nameRE.MatchString(s) }

// --- command position ------------------------------------------------------

var shells = map[string]bool{"bash": true, "sh": true, "zsh": true, "dash": true, "ksh": true}

// wrappers maps a wrapper command to the options that take a separate value.
var wrapperOpts = map[string]map[string]bool{
	"env":     {"-u": true, "-C": true, "-S": true, "--unset": true, "--chdir": true},
	"command": {},
	"exec":    {"-a": true},
	"builtin": {},
	"nohup":   {},
	"setsid":  {},
	"time":    {"-f": true, "-o": true, "--format": true, "--output": true},
	"nice":    {"-n": true, "--adjustment": true},
	"timeout": {"-s": true, "-k": true, "--signal": true, "--kill-after": true},
	"sudo":    {"-u": true, "-g": true, "-h": true, "-p": true, "-C": true, "-D": true, "-R": true, "-T": true, "-r": true, "-t": true, "-U": true},
	"doas":    {"-u": true, "-C": true},
	"xargs":   {"-a": true, "-d": true, "-E": true, "-I": true, "-L": true, "-n": true, "-P": true, "-s": true},
	"stdbuf":  {"-i": true, "-o": true, "-e": true},
	"ionice":  {"-c": true, "-n": true, "-p": true},
}

var dynamicTriggers = map[string]bool{"push": true, "commit": true, "merge": true, "config": true, "pr": true, "api": true, "pull": true}

func (c *checker) command(args []arg, info stmtInfo) {
	for len(args) > 0 && c.err == nil {
		first := args[0]
		if first.dyn {
			for _, a := range args[1:] {
				if !a.dyn && dynamicTriggers[a.val] {
					c.deny("the command name is unexpanded and its arguments name git or gh work (%s); write the command out", a.val)
					return
				}
			}
			return
		}
		base := path.Base(first.val)
		if opts, ok := wrapperOpts[base]; ok {
			args = c.peel(base, args[1:], opts)
			continue
		}
		switch {
		case base == "git":
			c.git(args[1:])
		case base == "gh":
			c.gh(args[1:])
		case shells[base]:
			c.shell(args[1:], info)
		case base == "eval":
			c.eval(args[1:])
		case base == "cd" || base == "pushd":
			c.cd(args[1:])
		default:
		}
		return
	}
}

// peel drops a wrapper's own options and arguments and returns the command it runs.
func (c *checker) peel(name string, args []arg, withValue map[string]bool) []arg {
	for len(args) > 0 {
		a := args[0]
		if a.dyn {
			return args
		}
		if a.val == "--" {
			args = args[1:]
			break
		}
		if k, v, ok := isAssignWord(a); ok && (name == "env" || name == "sudo" || name == "doas") {
			c.checkEnv(k, arg{val: v, dyn: a.dyn})
			args = args[1:]
			continue
		}
		if strings.HasPrefix(a.val, "-") && len(a.val) > 1 {
			if withValue[a.val] && len(args) > 1 {
				args = args[2:]
			} else {
				args = args[1:]
			}
			continue
		}
		break
	}
	if name == "timeout" && len(args) > 0 {
		args = args[1:] // the duration
	}
	return args
}

func (c *checker) cd(args []arg) {
	i := 0
	for i < len(args) && !args[i].dyn && strings.HasPrefix(args[i].val, "-") && args[i].val != "-" {
		i++
	}
	if i >= len(args) || args[i].dyn || args[i].val == "-" {
		c.dirUnknown = true
		return
	}
	c.dir = joinDir(c.dir, args[i].val)
}

func joinDir(base, rel string) string {
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Join(base, rel)
}

// --- shells and eval -------------------------------------------------------

func (c *checker) shell(args []arg, info stmtInfo) {
	sawC, sawS := false, false
	i := 0
loop:
	for i < len(args) {
		a := args[i]
		if a.dyn {
			break
		}
		v := a.val
		switch {
		case v == "--":
			i++
			break loop
		case v == "-o" || v == "+o" || v == "-O" || v == "+O":
			i += 2
		case strings.HasPrefix(v, "--"):
			i++
		case len(v) > 1 && (v[0] == '-' || v[0] == '+'):
			if v[0] == '-' && strings.Contains(v, "c") {
				sawC = true
			}
			if v[0] == '-' && strings.Contains(v, "s") {
				sawS = true
			}
			i++
		default:
			break loop
		}
	}
	if sawC {
		if i >= len(args) {
			return
		}
		if args[i].dyn {
			c.deny("a shell runs a command string that is not written out; write the command out")
			return
		}
		saved := c.stdin
		c.stdin = c.stdin || info.piped || info.stdinRedir
		c.parse(args[i].val)
		c.stdin = saved
		return
	}
	if i < len(args) && !sawS {
		return // a script file
	}
	if info.piped || info.stdinRedir || info.parentStdin {
		c.deny("a shell reads commands from stdin, so they cannot be checked")
	}
}

func (c *checker) eval(args []arg) {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a.dyn {
			c.deny("eval runs text that is not written out; write the command out")
			return
		}
		parts = append(parts, a.val)
	}
	if len(parts) > 0 {
		c.parse(strings.Join(parts, " "))
	}
}

// --- git ---------------------------------------------------------------

func (c *checker) checkGitConfigKV(kv arg) {
	if kv.dyn {
		c.deny("git -c is given an unexpanded value; core.hooksPath and aliases cannot be ruled out")
		return
	}
	key := strings.ToLower(kv.val)
	if k, _, ok := strings.Cut(key, "="); ok {
		key = k
	}
	switch {
	case key == "core.hookspath":
		c.deny("setting core.hooksPath would turn the git hooks off")
	case strings.HasPrefix(key, "alias."):
		c.deny("defining a git alias is not allowed; write the git command out")
	default:
	}
}

func (c *checker) git(args []arg) {
	dir, unknown := c.dir, c.dirUnknown
	i := 0
	for i < len(args) {
		a := args[i]
		if a.dyn {
			c.deny("git has an unexpanded option or subcommand; write it out")
			return
		}
		v := a.val
		switch {
		case v == "-c" || v == "--config-env":
			if i+1 >= len(args) {
				return
			}
			c.checkGitConfigKV(args[i+1])
			i += 2
		case strings.HasPrefix(v, "--config-env="):
			c.checkGitConfigKV(arg{val: strings.TrimPrefix(v, "--config-env=")})
			i++
		case strings.HasPrefix(v, "-c") && !strings.HasPrefix(v, "--") && len(v) > 2:
			c.checkGitConfigKV(arg{val: v[2:]})
			i++
		case v == "-C":
			if i+1 >= len(args) {
				return
			}
			if args[i+1].dyn {
				unknown = true
			} else {
				dir = joinDir(dir, args[i+1].val)
			}
			i += 2
		case v == "--git-dir" || v == "--work-tree" || v == "--namespace" || v == "--super-prefix":
			unknown = true
			i += 2
		case strings.HasPrefix(v, "--git-dir=") || strings.HasPrefix(v, "--work-tree="):
			unknown = true
			i++
		case strings.HasPrefix(v, "-"):
			i++
		default:
			c.gitSub(v, args[i+1:], dir, unknown)
			return
		}
	}
}

func (c *checker) gitSub(sub string, rest []arg, dir string, unknown bool) {
	switch sub {
	case "commit":
		c.commit(rest)
	case "push":
		c.push(rest, dir, unknown)
	case "config":
		c.gitConfig(rest)
	default:
		for _, a := range rest {
			if !a.dyn && noVerify(a.val) {
				c.deny("--no-verify is not allowed on git %s; fix what the hook reports", sub)
				return
			}
		}
	}
}

// noVerify matches --no-verify and the abbreviations git accepts.
func noVerify(w string) bool {
	return strings.HasPrefix(w, "--no-v") && strings.HasPrefix("--no-verify", w)
}

var commitValueOpts = map[string]bool{
	"--message": true, "--file": true, "--reuse-message": true, "--reedit-message": true,
	"--template": true, "--author": true, "--date": true, "--cleanup": true,
	"--fixup": true, "--squash": true,
}

// shortCluster scans a short-option cluster such as -anm. It denies -n, and
// reports whether the cluster ends in an option whose value is the next word.
func (c *checker) shortCluster(w string, valueChars string) (valueNext bool) {
	rest := w[1:]
	for rest != "" {
		ch := rest[0]
		rest = rest[1:]
		switch {
		case ch == 'n':
			c.deny("git commit -n skips the hooks and is not allowed; fix what the hook reports")
			return false
		case strings.IndexByte(valueChars, ch) >= 0:
			return rest == ""
		default:
		}
	}
	return false
}

func (c *checker) commit(rest []arg) {
	skip := false
	for _, a := range rest {
		if c.err != nil {
			return
		}
		if skip {
			skip = false
			continue
		}
		w := a.val
		if a.dyn {
			w = a.prefix
			// A dynamic word is fine only as an option's glued value.
			if strings.HasPrefix(w, "--") {
				name, _, _ := strings.Cut(w, "=")
				if strings.Contains(w, "=") && commitValueOpts[name] {
					continue
				}
			} else if len(w) > 1 && w[0] == '-' {
				before := c.err
				next := c.shortCluster(w, "mFCct")
				if c.err == before && next {
					continue
				}
				if c.err == before && hasValueChar(w[1:], "mFCct") {
					continue
				}
			}
			c.deny("git commit has an argument that is not written out; only a message value may be dynamic")
			return
		}
		switch {
		case noVerify(w):
			c.deny("git commit --no-verify is not allowed; fix what the hook reports")
		case commitValueOpts[w]:
			skip = true
		case strings.HasPrefix(w, "--"):
		case len(w) > 1 && w[0] == '-':
			skip = c.shortCluster(w, "mFCct")
		default:
		}
	}
}

func hasValueChar(cluster, valueChars string) bool {
	for i := 0; i < len(cluster); i++ {
		if cluster[i] == 'n' {
			return false
		}
		if strings.IndexByte(valueChars, cluster[i]) >= 0 {
			return true
		}
	}
	return false
}

var readConfigFlags = map[string]bool{
	"--get": true, "--get-all": true, "--get-regexp": true, "--get-urlmatch": true,
	"-l": true, "--list": true,
}

func (c *checker) gitConfig(rest []arg) {
	read := false
	for _, a := range rest {
		if a.dyn {
			c.deny("git config is given an unexpanded argument; core.hooksPath and aliases cannot be ruled out")
			return
		}
		if readConfigFlags[a.val] {
			read = true
		}
	}
	if read {
		return
	}
	for _, a := range rest {
		key := strings.ToLower(a.val)
		switch {
		case strings.Contains(key, "hookspath"):
			c.deny("changing core.hooksPath would turn the git hooks off")
			return
		case strings.HasPrefix(key, "alias."):
			c.deny("defining a git alias is not allowed; write the git command out")
			return
		default:
		}
	}
}

func (c *checker) push(rest []arg, dir string, unknown bool) {
	force := false
	skip := false
	remoteSeen := false
	var refs []string
	for _, a := range rest {
		if a.dyn {
			c.deny("git push has an argument that is not written out; write the branch out")
			return
		}
		w := a.val
		if skip {
			skip = false
			continue
		}
		switch {
		case noVerify(w):
			c.deny("git push --no-verify is not allowed; fix what the hook reports")
			return
		case w == "--all" || w == "--mirror" || w == "--branches":
			c.deny("git push %s would update main; push the branch by name", w)
			return
		case strings.HasPrefix(w, "--fo"):
			force = true
		case w == "--repo" || w == "--push-option" || w == "--receive-pack" || w == "--exec" || w == "-o":
			skip = true
		case strings.HasPrefix(w, "--"):
		case len(w) > 1 && w[0] == '-':
			if strings.Contains(w, "f") {
				force = true
			}
		case !remoteSeen:
			remoteSeen = true
		default:
			refs = append(refs, w)
		}
	}
	cur := ""
	if !unknown {
		cur = c.branchOf(dir)
	}
	if len(refs) == 0 {
		if cur == "" || cur == "main" {
			c.deny("git push from main or from a branch that cannot be determined is not allowed; main changes only through a pull request")
		}
		return
	}
	for _, r := range refs {
		forced := false
		if strings.HasPrefix(r, "+") {
			forced = true
			r = r[1:]
		}
		dest := r
		if i := strings.LastIndex(r, ":"); i >= 0 {
			dest = r[i+1:]
		}
		dest = strings.TrimPrefix(dest, "refs/heads/")
		if dest == "HEAD" {
			dest = cur
		}
		if dest == "main" {
			c.deny("git push to main is not allowed; main changes only through a pull request")
			return
		}
		if (force || forced) && (dest == "" || dest != cur) {
			c.deny("a forced push is allowed only to the current feature branch")
			return
		}
	}
	if force && (cur == "" || cur == "main") {
		c.deny("a forced push is allowed only to the current feature branch")
	}
}

// gitBranch reads the checked-out branch of the repository at dir.
func gitBranch(dir string) string {
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// --- gh ----------------------------------------------------------------

func (c *checker) gh(args []arg) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.dyn {
			c.deny("gh has an unexpanded subcommand; write it out")
			return
		}
		switch {
		case a.val == "-R" || a.val == "--repo" || a.val == "--hostname":
			i++
		case strings.HasPrefix(a.val, "-"):
		default:
			pos = append(pos, a.val)
			if pos[0] == "api" {
				c.ghAPI(args[i+1:])
				return
			}
			if len(pos) == 2 {
				if pos[0] == "pr" && pos[1] == "merge" {
					c.deny("gh pr merge is not allowed; merging is the operator's decision")
				}
				return
			}
		}
	}
}

var (
	pullMergeRE = regexp.MustCompile(`(^|/)pulls/[^/]+/merge(/|$)`)
	mergesRE    = regexp.MustCompile(`(^|/)merges(/|$)`)
)

func protectedAPIPath(p string) bool {
	p = strings.TrimPrefix(p, "/")
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.Contains(p, "contents/") || strings.HasSuffix(p, "/contents") ||
		strings.Contains(p, "git/refs") || pullMergeRE.MatchString(p) || mergesRE.MatchString(p)
}

var graphqlWrites = []string{"mergePullRequest", "updateRef", "createCommitOnBranch", "mergeBranch"}

func (c *checker) ghAPI(args []arg) {
	var method arg
	var path arg
	pathSet := false
	fields := false
	var queries []arg
	skip := ""
	for _, a := range args {
		if skip != "" {
			switch skip {
			case "method":
				method = a
			case "field":
				fields = true
				queries = append(queries, a)
			case "input":
				fields = true
				queries = append(queries, arg{val: "query=@" + a.val})
			default:
			}
			skip = ""
			continue
		}
		if a.dyn {
			if !pathSet && !strings.HasPrefix(a.prefix, "-") {
				path, pathSet = a, true
			} else if strings.HasPrefix(a.prefix, "-X") || strings.HasPrefix(a.prefix, "--method=") {
				method = a
			} else {
				fields = fields || strings.HasPrefix(a.prefix, "-f") || strings.HasPrefix(a.prefix, "-F") || strings.HasPrefix(a.prefix, "--field") || strings.HasPrefix(a.prefix, "--raw-field")
				queries = append(queries, a)
			}
			continue
		}
		w := a.val
		switch {
		case w == "-X" || w == "--method":
			skip = "method"
		case strings.HasPrefix(w, "--method="):
			method = arg{val: strings.TrimPrefix(w, "--method=")}
		case strings.HasPrefix(w, "-X") && len(w) > 2:
			method = arg{val: w[2:]}
		case w == "-f" || w == "-F" || w == "--field" || w == "--raw-field":
			skip = "field"
		case strings.HasPrefix(w, "--field=") || strings.HasPrefix(w, "--raw-field="):
			fields = true
			_, v, _ := strings.Cut(w, "=")
			queries = append(queries, arg{val: v})
		case (strings.HasPrefix(w, "-f") || strings.HasPrefix(w, "-F")) && len(w) > 2 && !strings.HasPrefix(w, "--"):
			fields = true
			queries = append(queries, arg{val: w[2:]})
		case w == "--input":
			skip = "input"
		case strings.HasPrefix(w, "--input="):
			fields = true
			queries = append(queries, arg{val: "query=@" + strings.TrimPrefix(w, "--input=")})
		case w == "-H" || w == "--header" || w == "-q" || w == "--jq" || w == "-t" || w == "--template" ||
			w == "--hostname" || w == "--cache" || w == "-p" || w == "--preview":
			skip = "other"
		case strings.HasPrefix(w, "-"):
		default:
			if !pathSet {
				path, pathSet = a, true
			}
		}
	}
	if method.dyn {
		c.deny("gh api has a method that is not written out; write it out")
		return
	}
	if pathSet && !path.dyn && strings.TrimPrefix(path.val, "/") == "graphql" {
		for _, q := range queries {
			_, v, _ := strings.Cut(q.val, "=")
			if q.dyn || strings.HasPrefix(v, "@") {
				c.deny("gh api graphql query is not written out, so it cannot be checked")
				return
			}
			for _, name := range graphqlWrites {
				if strings.Contains(v, name) {
					c.deny("gh api graphql %s changes branches; changes go through a pull request", name)
					return
				}
			}
		}
		return
	}
	write := false
	switch strings.ToUpper(method.val) {
	case "PUT", "POST", "PATCH", "DELETE":
		write = true
	case "":
		write = fields
	default:
	}
	if !write || !pathSet {
		return
	}
	if path.dyn {
		c.deny("gh api writes to a path that is not written out; write it out")
		return
	}
	if protectedAPIPath(path.val) {
		c.deny("gh api writes to contents/, git/refs, pull merges and merges are not allowed; changes go through a pull request")
	}
}
