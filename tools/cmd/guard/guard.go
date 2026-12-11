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

type denial struct{ reason string }

func (d denial) Error() string { return d.reason }

// checker walks parsed commands. dir is the directory the next git command
// runs in when it is known; dirUnknown is set after a cd it cannot follow.
type checker struct {
	dir        string
	dirUnknown bool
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
	syntax.Walk(file, func(n syntax.Node) bool {
		if c.err != nil {
			return false
		}
		switch n := n.(type) {
		case *syntax.DeclClause:
			for _, as := range n.Args {
				c.checkAssign(as)
			}
		case *syntax.CallExpr:
			for _, as := range n.Assigns {
				c.checkAssign(as)
			}
			c.command(toArgs(n.Args))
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
		if !quoted && strings.ContainsRune("*?[", rune(ch)) {
			return false
		}
		if !quoted && ch == '{' && braceExpansionRE.MatchString(v[i:]) {
			return false
		}
		sb.WriteByte(ch)
	}
	return true
}

// braceExpansionRE matches the start of a bash brace expansion such as {a,b}
// or {1..3}; gh's {owner} and {repo} placeholders and HEAD@{1} are literal.
var braceExpansionRE = regexp.MustCompile(`^\{[^{}\s]*(,|\.\.)[^{}\s]*\}`)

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
			sb.WriteByte(byte(parseNum(s[i+1:j], 16)))
			i = j - 1
		case 'u', 'U':
			limit := 4
			if s[i] == 'U' {
				limit = 8
			}
			j := i + 1
			for j < len(s) && j < i+1+limit && isHex(s[j]) {
				j++
			}
			if j == i+1 {
				sb.WriteString(`\` + string(s[i]))
			} else {
				sb.WriteRune(rune(parseNum(s[i+1:j], 16)))
			}
			i = j - 1
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
				j++
			}
			sb.WriteByte(byte(parseNum(s[i:j], 8)))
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

func parseNum(s string, base int) int {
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
	return n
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
	case strings.Contains(strings.ToLower(v.val), "include"):
		c.deny("setting include.path or includeIf through %s is not allowed", name)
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

func (c *checker) command(args []arg) {
	dir, unknown := c.dir, c.dirUnknown
	restore := false
	defer func() {
		// env -C changes the directory for this command only.
		if restore {
			c.dir, c.dirUnknown = dir, unknown
		}
	}()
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
		if base == "xargs" || base == "parallel" {
			// They append words read from stdin, so a git or gh command they run cannot be checked.
			for _, a := range args[1:] {
				if a.dyn || path.Base(a.val) == "git" || path.Base(a.val) == "gh" {
					c.deny("%s runs git or gh with arguments read from stdin, which cannot be checked; run the command directly", base)
					return
				}
			}
		}
		if opts, ok := wrapperOpts[base]; ok {
			if base == "env" {
				restore = true
			}
			args = c.peel(base, args[1:], opts)
			continue
		}
		switch {
		case base == "git":
			c.git(args[1:])
		case base == "gh":
			c.gh(args[1:])
		case shells[base]:
			c.shell(args[1:])
		case base == "source" || base == ".":
			c.source(args[1:])
		case base == "eval":
			c.eval(args[1:])
		case base == "trap":
			c.trap(args[1:])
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
		if name == "env" {
			if rest, handled := c.envOption(a, args); handled {
				args = rest
				continue
			}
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

// envOption handles env's -S/--split-string (its value is a command line) and
// -C/--chdir (the directory the command runs in).
func (c *checker) envOption(a arg, args []arg) ([]arg, bool) {
	v := a.val
	value := func() (arg, []arg, bool) {
		switch {
		case v == "-S" || v == "--split-string" || v == "-C" || v == "--chdir":
			if len(args) < 2 {
				return arg{}, args[1:], false
			}
			return args[1], args[2:], true
		case strings.HasPrefix(v, "--split-string=") || strings.HasPrefix(v, "--chdir="):
			_, val, _ := strings.Cut(v, "=")
			return arg{val: val}, args[1:], true
		case strings.HasPrefix(v, "-S") && len(v) > 2 && !strings.HasPrefix(v, "--"):
			return arg{val: v[2:]}, args[1:], true
		case strings.HasPrefix(v, "-C") && len(v) > 2 && !strings.HasPrefix(v, "--"):
			return arg{val: v[2:]}, args[1:], true
		default:
			return arg{}, nil, false
		}
	}
	val, rest, ok := value()
	if !ok {
		return nil, false
	}
	if strings.HasPrefix(v, "-S") || strings.HasPrefix(v, "--split-string") {
		if val.dyn {
			c.deny("env -S runs a command line that is not written out; write it out")
		} else {
			c.parse(val.val)
		}
		return rest, true
	}
	if val.dyn {
		c.dirUnknown = true
	} else {
		c.dir = joinDir(c.dir, val.val)
	}
	return rest, true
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

func (c *checker) shell(args []arg) {
	sawC, sawS, info := false, false, false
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
		case v == "--version" || v == "--help":
			info = true
			i++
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
		c.parse(args[i].val)
		return
	}
	if info {
		return
	}
	if sawS || i >= len(args) {
		c.deny("a shell reads commands from stdin, so they cannot be checked; give it a script file or -c with the command written out")
		return
	}
	c.scriptOperand(args[i])
}

// scriptOperand denies a script that is not a plain file written out.
func (c *checker) scriptOperand(a arg) {
	switch {
	case a.dyn:
		c.deny("a shell or source reads a script that is not written out; write the file name out")
	case a.val == "-" || a.val == "/dev/stdin" || strings.HasPrefix(a.val, "/dev/fd/") || strings.HasPrefix(a.val, "/proc/self/fd/"):
		c.deny("a shell or source reads a script from stdin, so it cannot be checked")
	default:
	}
}

func (c *checker) source(args []arg) {
	if len(args) == 0 {
		return
	}
	c.scriptOperand(args[0])
}

func (c *checker) trap(args []arg) {
	if len(args) == 0 || (!args[0].dyn && strings.HasPrefix(args[0].val, "-")) {
		return
	}
	if args[0].dyn {
		c.deny("trap runs a command string that is not written out; write it out")
		return
	}
	c.parse(args[0].val)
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
	case strings.HasPrefix(key, "include.") || strings.HasPrefix(key, "includeif."):
		c.deny("setting include.path or includeIf is not allowed; an included file can set core.hooksPath")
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
		case v == "--git-dir" || v == "--work-tree" || v == "--namespace" || v == "--super-prefix" || v == "--attr-source":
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
		c.scanNoVerify(sub, rest)
	}
}

// valueOpts take the next word as a value, so that word is not an option.
var valueOpts = map[string]bool{
	"--grep": true, "--author": true, "--committer": true, "-S": true, "-G": true, "-e": true,
	"-m": true, "--message": true, "-F": true, "--file": true, "--format": true, "--pretty": true,
	"--since": true, "--until": true, "--after": true, "--before": true,
}

// scanNoVerify denies --no-verify (and abbreviations) in an option position.
func (c *checker) scanNoVerify(sub string, rest []arg) {
	skip := false
	for _, a := range rest {
		if skip {
			skip = false
			continue
		}
		if a.dyn {
			continue
		}
		if a.val == "--" {
			return
		}
		if noVerify(a.val) {
			c.deny("--no-verify is not allowed on git %s; fix what the hook reports", sub)
			return
		}
		skip = valueOpts[a.val]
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
		if !a.dyn && a.val == "--" {
			return // what follows are paths, not options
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

var configValueOpts = map[string]bool{"-f": true, "--file": true, "--blob": true, "--default": true, "--type": true}

// gitConfig denies what turns the hooks off or hides a bypass: core.hooksPath,
// aliases, include.path and includeIf, and any section removal or rename. A
// call is allowed through unchecked only when it is unambiguously a read.
func (c *checker) gitConfig(rest []arg) {
	for _, a := range rest {
		if a.dyn {
			c.deny("git config is given an unexpanded argument; core.hooksPath and aliases cannot be ruled out")
			return
		}
	}
	read := false
	var operands []string
	skip := false
	afterDD := false
	for _, a := range rest {
		w := a.val
		switch {
		case skip:
			skip = false
		case afterDD:
			operands = append(operands, w)
		case w == "--":
			afterDD = true
		case readConfigFlags[w]:
			read = true
		case configValueOpts[w]:
			skip = true
		case strings.HasPrefix(w, "-") && len(w) > 1:
		default:
			operands = append(operands, w)
		}
	}
	if len(operands) > 0 && (operands[0] == "get" || operands[0] == "list") {
		read = true
		operands = operands[1:]
	}
	for _, a := range rest {
		for _, p := range []string{"--unset", "--add", "--replace", "--remove", "--rename", "--edit"} {
			if strings.HasPrefix(a.val, p) {
				read = false
			}
		}
	}
	if read && !afterDD && len(operands) <= 2 {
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
		case strings.HasPrefix(key, "include.") || strings.HasPrefix(key, "includeif."):
			c.deny("setting include.path or includeIf is not allowed; an included file can set core.hooksPath")
			return
		case key == "--remove-section" || key == "--rename-section" || key == "remove-section" || key == "rename-section":
			c.deny("removing or renaming a git config section can clear core.hooksPath and is not allowed")
			return
		case key == "-e" || key == "--edit" || key == "edit":
			c.deny("editing git config by hand is not allowed")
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
		if dest == "HEAD" || dest == "@" {
			if cur == "" {
				c.deny("git push of HEAD from a branch that cannot be determined counts as a push to main; write the branch out")
				return
			}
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
				if pos[0] == "alias" && (pos[1] == "set" || pos[1] == "import") {
					c.deny("defining a gh alias is not allowed; write the gh command out")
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
	p = normalAPIPath(p)
	return strings.Contains(p, "contents/") || strings.HasSuffix(p, "/contents") ||
		strings.Contains(p, "git/refs") || pullMergeRE.MatchString(p) || mergesRE.MatchString(p)
}

var graphqlWrites = []string{"mergePullRequest", "updateRef", "createCommitOnBranch", "mergeBranch", "enablePullRequestAutoMerge"}

// normalAPIPath drops a scheme and host, the leading slash and any query.
func normalAPIPath(p string) string {
	if _, after, ok := strings.Cut(p, "://"); ok {
		if _, rest, ok := strings.Cut(after, "/"); ok {
			p = rest
		} else {
			p = ""
		}
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.Trim(p, "/")
}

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
			method = arg{val: strings.TrimPrefix(w[2:], "=")}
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
	if pathSet && !path.dyn && normalAPIPath(path.val) == "graphql" {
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
