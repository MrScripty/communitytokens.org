package main

import (
	"regexp"
	"strings"
)

var (
	remoteRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	tagLike  = regexp.MustCompile(`^[vV][0-9]`)
)

// isBranch is BRANCH: a name git check-ref-format --branch accepts, other
// than main, master, HEAD, a refs/, heads/, tags/ or remotes/ path, or a
// tag-like v1.2.3.
func isBranch(b string) bool {
	if !branchRE.MatchString(b) || tagLike.MatchString(b) {
		return false
	}
	for _, bad := range []string{"..", "//", "@{", "/."} {
		if strings.Contains(b, bad) {
			return false
		}
	}
	if strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") {
		return false
	}
	for _, part := range strings.Split(b, "/") {
		if strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	l := strings.ToLower(b)
	if l == "main" || l == "master" || l == "head" {
		return false
	}
	for _, p := range []string{"refs/", "heads/", "tags/", "remotes/"} {
		if strings.HasPrefix(l, p) {
			return false
		}
	}
	return true
}

// dest is one destination a push writes.
type dest struct {
	branch string // "" with head set: HEAD, resolved to the current branch
	head   bool
	forced bool
	bare   bool // B with no colon: needs remote.<r>.push empty
}

// pushCmd applies G3 and G5 to G7, then G4.
func (c *checker) pushCmd(rest []field, g gitCall) {
	c.noVerify("push", rest)
	if c.err != nil {
		return
	}
	force, del := false, false
	var leases []string
	var operands []string
	afterDD := false
	for _, f := range rest {
		if f.dyn {
			c.denyf("W3", pushForm, "git push takes only written-out options, remote and branches; %s is not written out", f.show())
			return
		}
		v := f.val
		if afterDD {
			operands = append(operands, v)
			continue
		}
		switch {
		case v == "--":
			afterDD = true
		case pushFlags[v]:
		case pushForce[v]:
			force = true
		case strings.HasPrefix(v, "--force-with-lease="):
			force = true
			ref, _, _ := strings.Cut(strings.TrimPrefix(v, "--force-with-lease="), ":")
			leases = append(leases, ref)
		case v == "-d" || v == "--delete":
			del = true
		case len(v) > 1 && v[0] == '-' && v[1] != '-':
			for _, ch := range v[1:] {
				if !strings.ContainsRune("uqvnf", ch) {
					c.denyf("G5", pushForm, "git push %s is not on the guard's list of push options", v)
					return
				}
				if ch == 'f' {
					force = true
				}
			}
		case strings.HasPrefix(v, "-"):
			c.denyf("G5", pushForm, "git push %s is not on the guard's list of push options", v)
			return
		default:
			operands = append(operands, v)
		}
	}
	remote := ""
	if len(operands) > 0 {
		remote = operands[0]
		if !remoteRE.MatchString(remote) {
			c.denyf("G5", pushForm, "the push remote %q must be a remote name, not a URL or path", remote)
			return
		}
	}
	var dests []dest
	for _, r := range operands[min(1, len(operands)):] {
		d, ok := c.refspec(r, del)
		if !ok {
			return
		}
		dests = append(dests, d)
	}
	if del && len(dests) == 0 {
		c.deny("G5", "git push --delete needs the branch to delete", "`git push origin --delete <branch>`")
		return
	}
	if len(dests) == 0 {
		c.barePush(remote, force, leases, g)
	} else {
		c.namedPush(remote, dests, force, leases, g)
	}
	if c.err == nil {
		c.hooksOn(g)
	}
}

// refspec applies G5's refspec forms.
func (c *checker) refspec(r string, del bool) (dest, bool) {
	bad := func(why string) (dest, bool) {
		c.denyf("G5", pushForm, "the refspec %q %s; a push names HEAD, HEAD:<branch>, HEAD:refs/heads/<branch> or <branch>", r, why)
		return dest{}, false
	}
	s := r
	d := dest{}
	if strings.HasPrefix(s, "+") {
		if del {
			return bad("forces a deletion")
		}
		d.forced = true
		s = s[1:]
	}
	if del {
		if !isBranch(s) {
			return bad("is not a branch the guard lets an agent delete")
		}
		d.branch = s
		return d, true
	}
	switch {
	case s == "HEAD":
		d.head = true
	case strings.HasPrefix(s, "HEAD:"):
		b := strings.TrimPrefix(strings.TrimPrefix(s, "HEAD:"), "refs/heads/")
		if !isBranch(b) {
			return bad("does not name a feature branch")
		}
		d.branch = b
	case strings.HasPrefix(s, ":"):
		if d.forced || !isBranch(s[1:]) {
			return bad("does not delete a feature branch")
		}
		d.branch = s[1:]
	case !strings.Contains(s, ":"):
		if !isBranch(s) {
			return bad("does not name a feature branch")
		}
		d.branch, d.bare = s, true
	default:
		return bad("is not a form the guard reads")
	}
	return d, true
}

// curUnknownWhy and curUnknownForm explain a G8 denial for an unknown
// branch: what makes it unknown, and the forms that keep it known.
const (
	curUnknownWhy = "A branch command followed by ; or a newline may have failed, a checkout of a name that is not a local branch may have left HEAD anywhere, and a cd, condition, function or detached HEAD hides it; " +
		"`git checkout -- <path>` restores a file and keeps the branch"
	curUnknownForm = "`git switch <branch> && git push -u origin HEAD`, or `git push -u origin HEAD` from a feature branch in its own call"
)

func (c *checker) namedPush(remote string, dests []dest, force bool, leases []string, g gitCall) {
	cur, fromInput, curOK := c.currentBranch(g)
	rule := "G5"
	if fromInput {
		rule = "G8"
	}
	needCur := force || len(leases) > 0
	for _, d := range dests {
		if d.head {
			if !curOK {
				c.deny("G8", "the current branch is not known here, so HEAD cannot be checked. "+curUnknownWhy, curUnknownForm)
				return
			}
			if !isBranch(cur) {
				c.denyf(rule, pushForm, "HEAD is %s, which is not a feature branch", cur)
				return
			}
			d.branch = cur
		}
		if d.forced || force {
			needCur = true
			if !curOK {
				c.deny("G8", "the current branch is not known here, so a forced push cannot be checked. "+curUnknownWhy, "`git push --force-with-lease origin HEAD` in its own call")
				return
			}
			if d.branch != cur {
				c.denyf("G7", "`git push --force-with-lease origin HEAD`", "a forced push may only update the current branch %s, not %s", cur, d.branch)
				return
			}
		}
		if d.bare {
			if !g.dirOK {
				c.deny("G8", "the directory is not known, so remote.<remote>.push cannot be read", pushForm)
				return
			}
			specs, err := c.env.repo.RemotePush(g.dir, remote)
			if err != nil || len(specs) > 0 {
				c.denyf("G5", "`git push origin HEAD:"+d.branch+"`", "remote.%s.push is set (or unreadable), so a bare branch name could push elsewhere", remote)
				return
			}
		}
	}
	if needCur {
		c.leases(leases, cur, curOK)
	}
}

func (c *checker) leases(leases []string, cur string, curOK bool) {
	for _, l := range leases {
		if !curOK || (l != cur && l != "refs/heads/"+cur) {
			c.denyf("G7", "`git push --force-with-lease origin HEAD`", "--force-with-lease=%s does not name the current branch", l)
			return
		}
	}
}

// barePush is G6: git push or git push <remote>.
func (c *checker) barePush(remote string, force bool, leases []string, g gitCall) {
	cur, fromInput, ok := c.currentBranch(g)
	switch {
	case !ok:
		c.deny("G8", "the current branch is not known here, so a push without a refspec cannot be checked. "+curUnknownWhy, curUnknownForm)
		return
	case !isBranch(cur):
		c.denyf("G6", pushForm, "a push without a refspec from %s is not allowed", cur)
		return
	case fromInput:
		c.deny("G6", "the branch changed earlier in this input, so where a push without a refspec goes cannot be read", pushForm)
		return
	}
	ref, err := c.env.repo.PushRef(g.dir)
	r, okRef := strings.CutPrefix(ref, "refs/remotes/")
	r, okSuf := strings.CutSuffix(r, "/"+cur)
	if err != nil || !okRef || !okSuf || !remoteRE.MatchString(r) || (remote != "" && r != remote) {
		c.denyf("G6", pushForm, "@{push} is %q, not refs/remotes/<remote>/%s, so the push could go elsewhere", ref, cur)
		return
	}
	mirror, err := c.env.repo.RemoteMirror(g.dir, r)
	if err != nil || mirror {
		c.denyf("G6", pushForm, "remote.%s.mirror is true or unreadable", r)
		return
	}
	specs, err := c.env.repo.RemotePush(g.dir, r)
	if err != nil || len(specs) > 0 {
		c.denyf("G6", pushForm, "remote.%s.push is set or unreadable, so a push without a refspec pushes those refspecs", r)
		return
	}
	if force || len(leases) > 0 {
		c.leases(leases, cur, true)
	}
}

// --- G9 git config ---------------------------------------------------------------

func (c *checker) configCmd(rest []field, g gitCall) {
	const allowed = "`git config <key> <value>` for a key on the guard's list, `git config core.hooksPath .githooks`, or a read"
	var operands []field
	readMode, writeMode := 0, 0
	sub := ""
	afterDD := false
	expectValue := false
	for _, f := range rest {
		if expectValue {
			expectValue = false
			if f.dyn && f.split {
				c.denyf("W3", "", "the value %s can split into several words", f.show())
				return
			}
			continue
		}
		if afterDD {
			operands = append(operands, f)
			continue
		}
		if f.dyn {
			if strings.HasPrefix(f.prefix, "-") {
				c.denyf("W3", allowed, "a git config option is not written out")
				return
			}
			operands = append(operands, f)
			continue
		}
		v := f.val
		switch {
		case v == "--":
			afterDD = true
		case configFlags[v]:
		case configValueFlags[v]:
			expectValue = true
		case strings.HasPrefix(v, "--file=") || strings.HasPrefix(v, "--type=") || strings.HasPrefix(v, "--default="):
		case configReadModes[v]:
			readMode++
		case configWriteModes[v]:
			writeMode++
		case sub == "" && len(operands) == 0 && readMode+writeMode == 0 && (v == "get" || v == "list" || v == "set"):
			sub = v
		case sub == "set" && (v == "--all" || v == "--append"):
		case sub == "get" && (configGetFlags[v] || strings.HasPrefix(v, "--value=") || strings.HasPrefix(v, "--url=")):
		case strings.HasPrefix(v, "-"):
			c.denyf("G9", allowed, "git config %s is not on the guard's list (it may unset, edit, rename or remove config)", v)
			return
		default:
			if sub == "" && len(operands) == 0 && set("unset", "remove-section", "rename-section", "edit", "rename")[v] {
				c.denyf("G9", allowed, "git config %s changes config the guard cannot check", v)
				return
			}
			operands = append(operands, f)
		}
	}
	modes := readMode + writeMode
	if sub != "" {
		modes++
	}
	if modes > 1 {
		c.deny("G9", "git config mixes a read and a write mode", allowed)
		return
	}
	read := readMode > 0 || sub == "get" || sub == "list" || (modes == 0 && len(operands) <= 1)
	if read {
		if afterDD || len(operands) > 2 {
			c.deny("G9", "a git config read takes at most two operands and nothing after --", allowed)
			return
		}
		if len(operands) > 0 && operands[0].dyn {
			c.deny("W3", "a git config key is not written out", allowed)
		}
		return
	}
	if len(operands) != 2 {
		c.denyf("G9", allowed, "a git config write takes a key and one value, not %d operands", len(operands))
		return
	}
	key, val := operands[0], operands[1]
	if key.dyn {
		c.deny("W3", "a git config key is not written out", allowed)
		return
	}
	if val.dyn && val.split {
		c.denyf("W3", "the value in double quotes", "the value %s can split into several words", val.show())
		return
	}
	if strings.EqualFold(key.val, "core.hooksPath") {
		if val.dyn || val.val != ".githooks" {
			c.deny("G9", "core.hooksPath may only be set to .githooks", "`git config core.hooksPath .githooks`")
			return
		}
	} else if !keyListed(key.val, cfgKeys) {
		c.denyf("G9", allowed, "git config %s is not on the guard's list of keys", key.val)
		return
	}
	c.moved(g)
}
