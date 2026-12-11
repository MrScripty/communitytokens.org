package main

// The guard's lists, transcribed from testdata/tables.txt (the round-3
// contract, read from git 2.41.0 and gh 2.105.0 on the laptop, with the
// round-4 rulings noted in place). Each list is named after its table there.

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

func union(sets ...map[string]bool) map[string]bool {
	m := map[string]bool{}
	for _, s := range sets {
		for k := range s {
			m[k] = true
		}
	}
	return m
}

// shells are parsed (C3); otherShells deny (C4).
var (
	shells      = set("bash", "sh", "zsh", "dash", "ksh")
	otherShells = set("fish", "tcsh", "csh", "mksh", "oksh", "yash", "posh", "busybox", "toybox",
		"elvish", "nu", "xonsh", "pwsh", "osh", "rc", "es")
)

// prefixes are peeled by their exact grammars (C2).
var prefixes = set("command", "builtin", "exec", "time", "nice", "nohup", "timeout", "stdbuf", "env")

// nonexec never run their arguments (C8). rg, mise and brew are decided by
// their arguments in nonExec.
var nonexec = set("echo", "printf", "grep", "egrep", "fgrep", "rg", "ag", "cat", "head", "tail", "less",
	"more", "wc", "ls", "stat", "file", "which", "type", "whereis", "man", "readlink", "realpath",
	"basename", "dirname", "test", "[", "mkdir", "rmdir", "rm", "cp", "mv", "ln", "touch", "chmod",
	"sort", "uniq", "cut", "tr", "diff", "cmp", "comm", "jq", "yq", "tee", "sed", "shellcheck", "shfmt",
	"gofmt", "goimports", "du", "df", "od", "xxd", "base64", "shasum", "sha256sum", "date", "kill",
	"pgrep", "ps", "mise", "brew")

// quietBuiltins are shell builtins that run none of their arguments. They are
// not on NONEXEC in the tables; without them C8 would deny `set -- git` and
// `read git` style lines for no gain.
var quietBuiltins = set("true", "false", ":", "read", "shift", "unset", "wait", "exit", "return", "break",
	"continue", "set", "getopts", "umask", "ulimit", "shopt", "jobs", "times", "dirs", "let")

// declBuiltins set variables from their arguments (E1), whether written as
// themselves or reached through builtin, command or quoting.
var declBuiltins = set("export", "declare", "typeset", "readonly", "local")

var (
	miseRunners = set("exec", "x", "run", "r", "watch", "w", "shell", "en", "activate")
	brewRunners = set("bundle", "sh", "ruby", "irb")
)

// runners may not be an xargs or parallel target (C7), and deny when an
// argument is not written out (C8). The final review adds hash, whose -p
// makes a name run a path, and mapfile and readarray, whose -C runs a
// callback.
var runners = union(prefixes, shells, otherShells, set("xargs", "parallel", "find", "watch", "eval", "sudo",
	"doas", "su", "ssh", "caffeinate", "arch", "script", "flock", "setsid", "ionice", "chrt", "taskset",
	"tmux", "screen", "docker", "podman", "mise", "brew", "npx", "bunx", "pnpm", "xcrun", "sandbox-exec",
	"chroot", "unbuffer", "hyperfine", "entr", "watchexec", "nix-shell", "busybox", "hash", "mapfile", "readarray"))

// promptVars are expanded, command substitutions included, each time bash
// prints them: PS4 by set -x, the rest at an interactive prompt (E2).
var promptVars = set("PS0", "PS1", "PS2", "PS4")

// tierF are the git subcommands that pass with no option scan, except the
// checks in tierFChecks (G2).
var tierF = set("add", "annotate", "apply", "archive", "bisect", "blame", "branch", "bugreport", "bundle",
	"cat-file", "check-attr", "check-ignore", "check-mailmap", "check-ref-format", "checkout", "cherry",
	"clean", "clone", "column", "commit-graph", "count-objects", "describe", "diagnose", "diff",
	"diff-files", "diff-index", "diff-tree", "fetch", "for-each-ref", "format-patch", "fsck", "gc", "grep",
	"hash-object", "help", "init", "interpret-trailers", "log", "ls-files", "ls-remote", "ls-tree",
	"maintenance", "merge-base", "merge-file", "merge-tree", "mktree", "multi-pack-index", "mv",
	"name-rev", "notes", "pack-refs", "patch-id", "prune", "range-diff", "read-tree", "reflog", "remote",
	"repack", "replace", "rerere", "reset", "restore", "rev-list", "rev-parse", "rm", "shortlog", "show",
	"show-branch", "show-ref", "sparse-checkout", "stash", "status", "stripspace", "submodule", "switch",
	"symbolic-ref", "tag", "update-index", "update-ref", "var", "verify-commit", "verify-tag", "version",
	"whatchanged", "worktree", "write-tree")

// hooked are the builtins whose --git-completion-helper-all lists
// --no-verify (G3); tierH adds the two that also run hooks (G4).
var (
	hooked = set("commit", "merge", "pull", "rebase", "am", "push")
	tierH  = union(hooked, set("cherry-pick", "revert"))
)

// tierX are git commands the tables name as denied. They join the trigger
// names so that `sudo git-send-pack ...` is caught like `sudo git-push ...`.
var tierX = set("send-pack", "http-push", "commit-tree", "filter-branch", "filter-repo", "fast-import",
	"credential", "difftool", "mergetool", "send-email", "imap-send", "daemon", "shell", "receive-pack",
	"upload-pack", "for-each-repo", "hook", "p4", "svn", "cvsimport", "cvsexportcommit", "cvsserver",
	"archimport")

// triggers are the basenames C5 and C8 look for.
var triggers = func() map[string]bool {
	m := set("git", "gh", "bash", "sh", "zsh", "dash", "ksh", "fish", "tcsh", "csh", "mksh", "busybox")
	for name := range union(tierF, tierH, set("push", "config"), tierX) {
		m["git-"+name] = true
	}
	return m
}()

type optKind int

const (
	noValue optKind = iota
	required
	optional
)

// optTable lists the options of one subcommand that take a value (W3).
type optTable struct {
	long  map[string]optKind
	short map[byte]optKind
}

func opts(req, opt string) optTable {
	t := optTable{long: map[string]optKind{}, short: map[byte]optKind{}}
	add := func(list string, k optKind) {
		for _, o := range splitFields(list) {
			if len(o) == 2 && o[0] == '-' {
				t.short[o[1]] = k
			} else {
				t.long[o] = k
			}
		}
	}
	add(req, required)
	add(opt, optional)
	return t
}

// tierHValues are the VALUE_OPTS table. cherry-pick and revert are not in the
// table; their rows here only let a quoted variable be an option value.
var tierHValues = map[string]optTable{
	"commit": opts("-F --file -m --message -c --reedit-message -C --reuse-message -t --template --author --date --fixup --squash --trailer --cleanup --pathspec-from-file",
		"-S --gpg-sign -u --untracked-files"),
	"merge": opts("-s --strategy -X --strategy-option -m --message -F --file --cleanup --into-name",
		"-S --gpg-sign --log"),
	"pull": opts("-s --strategy -X --strategy-option --cleanup --depth --deepen --shallow-since --shallow-exclude --refmap -o --server-option --negotiation-tip --upload-pack",
		"-r --rebase -S --gpg-sign -j --jobs --log --signoff --recurse-submodules"),
	"rebase": opts("--onto -C --whitespace --empty -s --strategy -X --strategy-option -x --exec",
		"-S --gpg-sign -r --rebase-merges"),
	"am": opts("-C -p --quoted-cr --whitespace --directory --exclude --include --patch-format --resolvemsg --empty",
		"-S --gpg-sign --show-current-patch"),
	"cherry-pick": opts("-m --mainline --strategy -X --strategy-option --cleanup --empty", "-S --gpg-sign"),
	"revert":      opts("-m --mainline --strategy -X --strategy-option --cleanup --reference", "-S --gpg-sign"),
}

// nValueLetters are the short value letters for G3's -n rule.
var nValueLetters = map[string]string{"commit": "mFcCtSu", "am": "CpS"}

// PUSH (G5).
var (
	pushFlags = set("-u", "--set-upstream", "-q", "--quiet", "-v", "--verbose", "--progress", "--no-progress",
		"-n", "--dry-run", "--porcelain", "--atomic", "--thin", "--no-thin", "--verify", "-4", "-6",
		"--ipv4", "--ipv6")
	pushForce = set("-f", "--force", "--force-with-lease", "--force-if-includes")
)

// cfgKey is one CFG_KEYS row: section and name compare case-insensitively,
// the subsection exactly; "*" matches any.
type cfgKey struct{ section, sub, name string }

var cfgKeys = []cfgKey{
	{"user", "", "name"}, {"user", "", "email"}, {"user", "", "signingkey"}, {"commit", "", "gpgsign"},
	{"tag", "", "gpgsign"}, {"gpg", "", "format"}, {"init", "", "defaultbranch"}, {"advice", "", "*"},
	{"color", "*", "*"}, {"column", "", "ui"}, {"core", "", "quotepath"}, {"core", "", "autocrlf"},
	{"merge", "", "conflictstyle"}, {"pull", "", "rebase"}, {"pull", "", "ff"}, {"rebase", "", "autosquash"},
	{"rebase", "", "autostash"}, {"rerere", "", "enabled"}, {"fetch", "", "prune"}, {"diff", "", "noprefix"},
	{"diff", "", "renames"}, {"status", "", "showuntrackedfiles"}, {"log", "", "showsignature"},
	{"protocol", "file", "allow"}, {"safe", "", "directory"}, {"push", "", "autosetupremote"},
}

// editorKeys are allowed through git -c only, with the value checked as a
// command (E2).
var editorKeys = []cfgKey{{"core", "", "editor"}, {"sequence", "", "editor"}, {"core", "", "pager"}, {"pager", "", "*"}}

// CONFIG (G9).
var (
	configFlags = set("--local", "--global", "--worktree", "--bool", "--int", "--path", "--null", "-z",
		"--name-only", "--show-origin", "--show-scope", "--includes", "--no-includes")
	configValueFlags = set("-f", "--file", "--type", "--default")
	configReadModes  = set("--get", "--get-all", "--get-regexp", "--get-urlmatch", "-l", "--list")
	configWriteModes = set("--add", "--replace-all")
	configGetFlags   = set("--all", "--regexp", "--show-names", "--fixed-value")
)

// GIT_ENV and the gh names (E1); cmdVars are E2.
var (
	gitEnv = set("GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_PAGER", "GIT_TERMINAL_PROMPT", "GIT_AUTHOR_NAME",
		"GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
		"GIT_COMMITTER_DATE", "GIT_TRACE", "GIT_CURL_VERBOSE", "GIT_MERGE_AUTOEDIT", "GIT_OPTIONAL_LOCKS",
		"GIT_ADVICE", "GIT_CEILING_DIRECTORIES", "GIT_CONFIG_NOSYSTEM")
	ghEnv = set("GH_REPO", "GH_PAGER", "GH_DEBUG", "GH_PROMPT_DISABLED", "GH_NO_UPDATE_NOTIFIER", "GH_FORCE_TTY")
	// Final review: MANPAGER (man), BROWSER (gh browse; a colon-separated
	// list for Python's webbrowser) and LESSOPEN and LESSCLOSE (less, with
	// a leading | or - and %s for the file) run their values too.
	cmdVars = set("GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_PAGER", "GH_PAGER", "EDITOR", "VISUAL", "PAGER",
		"MANPAGER", "BROWSER", "LESSOPEN", "LESSCLOSE")
)

// GH_PAIRS (H2), with cobra aliases. A nil verb set means the group takes
// no verb; anyVerb allows every verb.
var anyVerb = set("*")

var ghPairs = map[string]map[string]bool{
	"pr":         set("view", "list", "ls", "status", "checks", "diff", "create", "new", "edit", "comment", "ready", "checkout", "co"),
	"issue":      set("view", "list", "ls", "status", "create", "new", "comment", "edit", "close", "reopen"),
	"run":        set("list", "ls", "view", "watch", "download", "rerun"),
	"repo":       set("view", "list", "ls", "clone", "read-file", "read-dir"),
	"release":    set("list", "ls", "view", "download"),
	"workflow":   set("list", "ls", "view"),
	"search":     anyVerb,
	"label":      set("list", "ls", "create"),
	"auth":       set("status"),
	"secret":     set("list", "ls"),
	"variable":   set("list", "ls", "get"),
	"ruleset":    set("list", "ls", "view", "check"),
	"rs":         set("list", "ls", "view", "check"),
	"cache":      set("list", "ls"),
	"config":     set("get", "list"),
	"alias":      set("list"),
	"extension":  set("list"),
	"extensions": set("list"),
	"ext":        set("list"),
	"browse":     nil,
}

// GH_READS (C7): the read-only pairs an xargs or parallel target may use.
var ghReads = map[string]map[string]bool{
	"pr":         set("view", "list", "ls", "status", "checks", "diff"),
	"issue":      set("view", "list", "ls", "status"),
	"run":        set("list", "ls", "view", "watch", "download"),
	"repo":       set("view", "list", "ls", "read-file", "read-dir"),
	"release":    set("list", "ls", "view", "download"),
	"workflow":   set("list", "ls", "view"),
	"search":     anyVerb,
	"label":      set("list", "ls"),
	"secret":     set("list", "ls"),
	"variable":   set("list", "ls", "get"),
	"ruleset":    set("list", "ls", "view", "check"),
	"cache":      set("list", "ls"),
	"config":     set("get", "list"),
	"alias":      set("list"),
	"extension":  set("list"),
	"extensions": set("list"),
	"ext":        set("list"),
}

// GH_API flags (H3): exact spellings. ghAPIValue take the next word or
// =value (long forms only); ghAPIFlags take none.
var (
	ghAPIFlags      = set("--paginate", "--slurp", "--silent", "--verbose", "-i", "--include")
	ghAPIShortValue = set("-X", "-f", "-F", "-H", "-q", "-t", "-p")
	ghAPILongValue  = set("--method", "--raw-field", "--field", "--header", "--jq", "--template", "--cache", "--input")
	ghAPILongNoEq   = set("--preview")
)

// GLOBAL_OPTS flags (G1); -C and -c are handled in git().
var globalFlags = set("--no-pager", "-P", "-p", "--paginate", "--no-optional-locks", "--literal-pathspecs", "--no-replace-objects")

// GRAPHQL_MUTATIONS (H7). Phase A denies every mutation; Phase B allows
// these top-level fields.
var graphqlMutations = set("resolveReviewThread", "unresolveReviewThread", "addPullRequestReviewThreadReply", "addComment")

// GATE_WORDS (C9).
const demoDayFlag = "--demo-day-override"

var secretPaths = []string{".communitytokens/config.json", ".ssh/ct_release_ed25519"}

// GATE_WRITERS (G4): commands whose operands count as writes. sed and perl
// count with -i; patch counts as a write the guard cannot place; dd counts
// its of= operand. The git subcommands are in gitWrites.
var gateWriters = set("chmod", "rm", "mv", "cp", "ln", "install", "tee", "truncate", "sed", "perl",
	"unlink", "shred", "rsync", "ditto", "patch", "dd")

func splitFields(s string) []string {
	var out []string
	start := -1
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	return out
}
