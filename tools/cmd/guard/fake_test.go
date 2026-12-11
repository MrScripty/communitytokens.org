package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// fakeRepo is one repository the fake world answers for.
type fakeRepo struct {
	top        string
	branch     string // "" means detached or unreadable
	pushRef    string
	remotePush map[string][]string
	mirror     map[string]bool
	hooksPath  string
	hooks      bool                   // .githooks with the three hooks, executable
	hookMode   map[string]fs.FileMode // overrides per hook; 0 removes it
	branches   []string               // local branches
	// gitDir and commonDir are what git rev-parse --git-dir and
	// --git-common-dir answer; "" means top/.git, a main checkout.
	gitDir    string
	commonDir string
}

func (w *fakeWorld) GitDirs(dir string) (gitDir, commonDir string, err error) {
	r := w.find(dir)
	if r == nil {
		return "", "", errFake
	}
	gitDir, commonDir = r.gitDir, r.commonDir
	if gitDir == "" {
		gitDir = filepath.Join(r.top, ".git")
	}
	if commonDir == "" {
		commonDir = gitDir
	}
	return gitDir, commonDir, nil
}

// fakeWorld stands in for git and the file system.
type fakeWorld struct {
	repos []*fakeRepo
}

var errFake = errors.New("fake: no repository")

func (w *fakeWorld) find(dir string) *fakeRepo {
	var best *fakeRepo
	for _, r := range w.repos {
		if (dir == r.top || strings.HasPrefix(dir, r.top+"/")) && (best == nil || len(r.top) > len(best.top)) {
			best = r
		}
	}
	return best
}

func (w *fakeWorld) Branch(dir string) (string, error) {
	r := w.find(dir)
	if r == nil || r.branch == "" {
		return "", errFake
	}
	return r.branch, nil
}

func (w *fakeWorld) PushRef(dir string) (string, error) {
	r := w.find(dir)
	if r == nil || r.pushRef == "" {
		return "", errFake
	}
	return r.pushRef, nil
}

func (w *fakeWorld) RemotePush(dir, remote string) ([]string, error) {
	r := w.find(dir)
	if r == nil {
		return nil, errFake
	}
	return r.remotePush[remote], nil
}

func (w *fakeWorld) RemoteMirror(dir, remote string) (bool, error) {
	r := w.find(dir)
	if r == nil {
		return false, errFake
	}
	return r.mirror[remote], nil
}

func (w *fakeWorld) HooksPath(dir string) (string, error) {
	r := w.find(dir)
	if r == nil {
		return "", errFake
	}
	return r.hooksPath, nil
}

func (w *fakeWorld) Toplevel(dir string) (string, error) {
	r := w.find(dir)
	if r == nil {
		return "", errFake
	}
	return r.top, nil
}

func (w *fakeWorld) LocalBranch(dir, name string) (bool, error) {
	r := w.find(dir)
	if r == nil {
		return false, errFake
	}
	for _, b := range r.branches {
		if b == name {
			return true, nil
		}
	}
	return false, nil
}

type fakeInfo struct {
	name string
	mode fs.FileMode
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return 0 }
func (i fakeInfo) Mode() fs.FileMode  { return i.mode }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.mode.IsDir() }
func (i fakeInfo) Sys() any           { return nil }

func (w *fakeWorld) stat(p string) (fs.FileInfo, error) {
	for _, r := range w.repos {
		if !r.hooks {
			continue
		}
		dir := filepath.Join(r.top, ".githooks")
		if p == dir {
			return fakeInfo{name: ".githooks", mode: fs.ModeDir | 0o755}, nil
		}
		if filepath.Dir(p) == dir {
			name := filepath.Base(p)
			mode := fs.FileMode(0o755)
			if m, ok := r.hookMode[name]; ok {
				mode = m
			}
			if mode == 0 {
				break
			}
			for _, h := range hookNames {
				if h == name {
					return fakeInfo{name: name, mode: mode}, nil
				}
			}
		}
	}
	return nil, fs.ErrNotExist
}

const fakeHome = "/fx/home"

func (w *fakeWorld) env() *env { return &env{repo: w, stat: w.stat, home: fakeHome} }

// repoOn is a repository on branch whose local branches are that branch,
// main and feat/x.
func repoOn(top, branch string) *fakeRepo {
	branches := []string{"main", "feat/x"}
	if branch != "main" && branch != "feat/x" {
		branches = append(branches, branch)
	}
	return &fakeRepo{top: top, branch: branch, pushRef: "refs/remotes/origin/" + branch,
		hooksPath: ".githooks", hooks: true, branches: branches}
}

// corpusWorld holds the fixtures the probe rows ran against: a feature
// repository, one on main, and the two repositories the round-3 probes made.
func corpusWorld() *fakeWorld {
	return &fakeWorld{repos: []*fakeRepo{
		repoOn("/fx/feat", "feat/x"),
		repoOn("/fx/main", "main"),
		repoOn("/fx/s/hm/w", "feat/z"),
		repoOn("/fx/s/mergee/w", "feat/y"),
	}}
}

// guardWorld holds the fixtures the ported guard tests use.
func guardWorld() *fakeWorld {
	return &fakeWorld{repos: []*fakeRepo{
		repoOn("/feat", "feat/x"),
		repoOn("/main", "main"),
	}}
}
