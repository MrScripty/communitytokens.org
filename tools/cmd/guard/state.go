package main

import (
	"context"
	"errors"
	"os"
	"os/exec" //nolint:depguard // the guard reads git's state; the exec rule keeps commands out of what producers run
	"strings"
	"time"
)

// repoReader reads the repository state G4 to G8 need. Every method answers
// for the repository that holds dir; an error means unknown.
type repoReader interface {
	Branch(dir string) (string, error)
	PushRef(dir string) (string, error)
	RemotePush(dir, remote string) ([]string, error)
	RemoteMirror(dir, remote string) (bool, error)
	HooksPath(dir string) (string, error)
	Toplevel(dir string) (string, error)
	// LocalBranch reports whether refs/heads/<name> exists.
	LocalBranch(dir, name string) (bool, error)
	// GitDirs returns the absolute git directory and common directory; in
	// a linked worktree git reads its config from the common directory.
	GitDirs(dir string) (gitDir, commonDir string, err error)
}

// gitReader runs git with no GIT_* variables from the hook's environment,
// GIT_OPTIONAL_LOCKS=0 and a 2 s timeout per read, remembering answers for
// the rest of the call.
type gitReader struct {
	memo map[string]memoEntry
}

type memoEntry struct {
	out  string
	code int
	err  error
}

func newGitReader() *gitReader { return &gitReader{memo: map[string]memoEntry{}} }

var errNotFound = errors.New("not set")

func readerEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0")
}

// run returns git's trimmed output and exit code; err is set when git did
// not run or did not finish.
func (r *gitReader) run(dir string, args ...string) (string, int, error) {
	key := dir + "\x00" + strings.Join(args, "\x00")
	if m, ok := r.memo[key]; ok {
		return m.out, m.code, m.err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: git, with the read-only arguments this file builds
	cmd.Env = readerEnv()
	cmd.Stdin = nil
	out, err := cmd.Output()
	m := memoEntry{out: strings.TrimRight(string(out), "\n")}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && ctx.Err() == nil:
		m.code = exit.ExitCode()
	default:
		m.err = err
	}
	r.memo[key] = m
	return m.out, m.code, m.err
}

func (r *gitReader) value(dir string, args ...string) (string, error) {
	out, code, err := r.run(dir, args...)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errNotFound
	}
	return out, nil
}

func (r *gitReader) Branch(dir string) (string, error) {
	return r.value(dir, "branch", "--show-current")
}

func (r *gitReader) PushRef(dir string) (string, error) {
	return r.value(dir, "rev-parse", "--symbolic-full-name", "@{push}")
}

func (r *gitReader) Toplevel(dir string) (string, error) {
	return r.value(dir, "rev-parse", "--show-toplevel")
}

func (r *gitReader) GitDirs(dir string) (gitDir, commonDir string, err error) {
	out, err := r.value(dir, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	gitDir, commonDir, ok := strings.Cut(out, "\n")
	if !ok || gitDir == "" || commonDir == "" {
		return "", "", errNotFound
	}
	return gitDir, commonDir, nil
}

// config reads one key; a key that is not set is "" with no error.
func (r *gitReader) config(dir string, args ...string) (string, error) {
	out, code, err := r.run(dir, append([]string{"config"}, args...)...)
	switch {
	case err != nil:
		return "", err
	case code == 1:
		return "", nil
	case code != 0:
		return "", errNotFound
	default:
		return out, nil
	}
}

func (r *gitReader) RemotePush(dir, remote string) ([]string, error) {
	out, err := r.config(dir, "--get-all", "remote."+remote+".push")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

func (r *gitReader) RemoteMirror(dir, remote string) (bool, error) {
	out, err := r.config(dir, "--type=bool", "--get", "remote."+remote+".mirror")
	return out == "true", err
}

func (r *gitReader) HooksPath(dir string) (string, error) {
	return r.config(dir, "--get", "core.hooksPath")
}

func (r *gitReader) LocalBranch(dir, name string) (bool, error) {
	_, code, err := r.run(dir, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	switch {
	case err != nil:
		return false, err
	case code == 0:
		return true, nil
	case code == 1:
		return false, nil
	default:
		return false, errNotFound
	}
}

// liveEnv is the guard's real outside world.
func liveEnv() *env {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/nonexistent-home"
	}
	return &env{repo: newGitReader(), stat: os.Stat, home: home}
}
