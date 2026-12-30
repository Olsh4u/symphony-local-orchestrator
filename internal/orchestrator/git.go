package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func git(repo string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", repo}, args...)...)
	b, e := c.CombinedOutput()
	if e != nil {
		return "", fmt.Errorf("git: %w: %s", e, strings.TrimSpace(string(b)))
	}
	return strings.TrimSuffix(string(b), "\n"), nil
}
func (k Kit) repo(track string) (string, error) {
	p := k.Config.Repositories[track]
	if p == "" || !filepath.IsAbs(p) {
		return "", errors.New("configure an absolute repository root")
	}
	p = filepath.Clean(p)
	real, e := filepath.EvalSymlinks(p)
	if e != nil || real != p {
		return "", errors.New("repository path unavailable or symlinked")
	}
	top, e := git(p, "rev-parse", "--show-toplevel")
	if e != nil || top != p {
		return "", errors.New("not the configured Git root")
	}
	return p, nil
}
func (k Kit) prepare(id string) error {
	t, e := k.task(id)
	if e != nil {
		return e
	}
	repo, e := k.repo(t.Track)
	if e != nil {
		return e
	}
	w := k.work(id)
	if st, e := os.Lstat(w); e == nil && st.Mode()&os.ModeSymlink != 0 {
		return errors.New("symlink workspace")
	}
	if exists(filepath.Join(w, ".git")) {
		return k.guard(id)
	}
	children, _ := os.ReadDir(w)
	if len(children) > 0 {
		return errors.New("workspace not empty; preserved")
	}
	_, e = git(repo, "worktree", "add", "--no-track", "-b", "local-agent/"+id, w, t.Base)
	return e
}
func (k Kit) guard(id string) error {
	t, e := k.task(id)
	if e != nil {
		return e
	}
	w := k.work(id)
	repo, e := k.repo(t.Track)
	if e != nil {
		return e
	}
	real, e := filepath.EvalSymlinks(w)
	if e != nil || real != w {
		return errors.New("invalid managed workspace")
	}
	top, e := git(w, "rev-parse", "--show-toplevel")
	if e != nil || top != w {
		return errors.New("invalid worktree")
	}
	common, e := git(w, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil {
		return e
	}
	expect, e := git(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil || common != expect {
		return errors.New("worktree repository mismatch")
	}
	branch, e := git(w, "branch", "--show-current")
	if e != nil || branch != "local-agent/"+id {
		return errors.New("task branch changed")
	}
	head, e := git(w, "rev-parse", "HEAD")
	if e != nil || head != t.Base {
		return errors.New("task HEAD changed; preserving workspace")
	}
	return nil
}
func (k Kit) changed(id string) ([]string, error) {
	if e := k.guard(id); e != nil {
		return nil, e
	}
	t, _ := k.task(id)
	a, e := git(k.work(id), "diff", "--name-only", "--no-renames", "-z", t.Base, "--")
	if e != nil {
		return nil, e
	}
	b, e := git(k.work(id), "ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return nil, e
	}
	set := map[string]bool{}
	for _, p := range strings.Split(a+b, "\x00") {
		if p != "" {
			set[p] = true
		}
	}
	paths := []string{}
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}
func (k Kit) diff(id string) error {
	paths, e := k.changed(id)
	if e != nil {
		return e
	}
	t, _ := k.task(id)
	w := k.work(id)
	d, e := git(w, "--no-pager", "diff", t.Base, "--")
	if e != nil {
		return e
	}
	fmt.Println(d)
	tracked, _ := git(w, "ls-files", "-z")
	set := map[string]bool{}
	for _, p := range strings.Split(tracked, "\x00") {
		set[p] = true
	}
	for _, p := range paths {
		if !set[p] && exists(filepath.Join(w, p)) {
			c := exec.Command("git", "-C", w, "--no-pager", "diff", "--no-index", "--", "/dev/null", p)
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			_ = c.Run()
		}
	}
	return nil
}
