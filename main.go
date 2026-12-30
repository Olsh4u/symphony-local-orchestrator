package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Model struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}
type Config struct {
	Repositories map[string]string `json:"repositories"`
	Models       map[string]Model  `json:"models"`
	Timeout      int               `json:"phase_timeout_seconds"`
	Codex        string            `json:"codex"`
	Mise         string            `json:"mise"`
	Vault        string            `json:"vault"`
}
type Task struct {
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Track       string           `json:"track"`
	Base        string           `json:"base"`
	Ref         string           `json:"ref"`
	Models      map[string]Model `json:"models"`
	Mode        string           `json:"mode"`
}
type Report struct {
	Status   string   `json:"status"`
	Summary  string   `json:"summary"`
	Steps    []string `json:"steps,omitempty"`
	Checks   []string `json:"checks,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Findings []string `json:"findings,omitempty"`
}
type Entry struct {
	Phase     string `json:"phase"`
	Iteration int    `json:"iteration"`
	Report    Report `json:"report"`
}
type Result struct {
	Status  string  `json:"status"`
	History []Entry `json:"history"`
	Summary string  `json:"summary,omitempty"`
}
type Kit struct {
	Root   string
	Data   string
	Config Config
}

var idRE = regexp.MustCompile("^LAB-[0-9a-f]{12}$")
var shaRE = regexp.MustCompile("^([0-9a-f]{40}|[0-9a-f]{64})$")
var phases = []string{"plan", "execute", "review"}

func exists(p string) bool { _, e := os.Stat(p); return e == nil }
func readJSON(p string, v any) error {
	b, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func writeJSON(p string, v any) error {
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".tmp-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), p)
}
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
func (k Kit) path(id, ext string) string { return filepath.Join(k.Data, "tasks", id+ext) }
func (k Kit) work(id string) string      { return filepath.Join(k.Data, "workspaces", id) }
func (k Kit) hist(id string) string      { return filepath.Join(k.Data, "history", id) }
func (k Kit) task(id string) (Task, error) {
	var t Task
	if !idRE.MatchString(id) {
		return t, errors.New("invalid task id")
	}
	p := k.path(id, ".json")
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() {
		return t, errors.New("unknown task")
	}
	e = readJSON(p, &t)
	if e == nil && !shaRE.MatchString(t.Base) {
		e = errors.New("invalid stored base")
	}
	return t, e
}
func (k Kit) ids() []string {
	paths, _ := filepath.Glob(filepath.Join(k.Data, "tasks", "LAB-*.json"))
	var ids []string
	for _, p := range paths {
		id := strings.TrimSuffix(filepath.Base(p), ".json")
		if idRE.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
func (k Kit) state(id string) string {
	switch {
	case exists(k.path(id, ".review")):
		return "REVIEW"
	case exists(k.path(id, ".paused")):
		return "PAUSED"
	case exists(filepath.Join(k.work(id), ".git")):
		return "WORKTREE"
	default:
		return "READY"
	}
}
func (k Kit) enqueue(track, desc, ref, mode string) (string, error) {
	repo, e := k.repo(track)
	if e != nil {
		return "", e
	}
	if strings.TrimSpace(desc) == "" || len(desc) > 16000 {
		return "", errors.New("task must contain 1–16000 bytes")
	}
	if ref == "" {
		ref = "HEAD"
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsRune(ref, 0) {
		return "", errors.New("invalid base ref")
	}
	base, e := git(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if e != nil || !shaRE.MatchString(base) {
		return "", errors.New("invalid base commit")
	}
	for _, phase := range phases {
		m := k.Config.Models[phase]
		if m.Model == "" || m.Model == "SET_AVAILABLE_MODEL" || !validEffort(m.Effort) {
			return "", fmt.Errorf("configure model and effort for %s", phase)
		}
	}
	id := fmt.Sprintf("LAB-%012x", time.Now().UnixMilli())
	for exists(k.path(id, ".json")) {
		time.Sleep(time.Millisecond)
		id = fmt.Sprintf("LAB-%012x", time.Now().UnixMilli())
	}
	title := strings.SplitN(strings.TrimSpace(desc), "\n", 2)[0]
	t := Task{title, desc, track, base, ref, k.Config.Models, mode}
	return id, writeJSON(k.path(id, ".json"), t)
}
func validEffort(s string) bool { return s == "low" || s == "medium" || s == "high" || s == "xhigh" }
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
func (k Kit) pause(id string) error {
	if _, e := k.task(id); e != nil {
		return e
	}
	if exists(k.path(id, ".review")) {
		return errors.New("already in review")
	}
	return os.WriteFile(k.path(id, ".paused"), nil, 0600)
}
func (k Kit) resume(id string) error {
	if _, e := k.task(id); e != nil {
		return e
	}
	if exists(k.path(id, ".review")) {
		return errors.New("already in review")
	}
	e := os.Remove(k.path(id, ".paused"))
	if e == nil || os.IsNotExist(e) {
		_ = os.Remove(k.path(id, ".phase"))
		return nil
	}
	return e
}
func (k Kit) promote(id string) error {
	t, e := k.task(id)
	if e != nil {
		return e
	}
	var r Result
	if t.Mode != "plan" || readJSON(k.path(id, ".review"), &r) != nil || r.Status != "planned" {
		return errors.New("only completed plan-only task can be promoted")
	}
	if e = writeJSON(filepath.Join(k.hist(id), "plan-only-final.json"), r); e != nil {
		return e
	}
	t.Mode = "auto"
	if e = writeJSON(k.path(id, ".json"), t); e != nil {
		return e
	}
	return os.Remove(k.path(id, ".review"))
}
func (k Kit) start() error {
	_ = os.Remove(filepath.Join(k.Data, "STOP"))
	f, e := os.OpenFile(filepath.Join(k.Data, "supervisor.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	self, e := os.Executable()
	if e != nil {
		return e
	}
	c := exec.Command(self, "worker")
	c.Env = append(os.Environ(), "ORCHESTRATOR_ROOT="+k.Root, "ORCHESTRATOR_DATA="+k.Data)
	c.Stdout = f
	c.Stderr = f
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e = c.Start(); e != nil {
		return e
	}
	return c.Process.Release()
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
func loadKit() (Kit, error) {
	var k Kit
	root := os.Getenv("ORCHESTRATOR_ROOT")
	if root == "" {
		self, e := os.Executable()
		if e != nil {
			return k, e
		}
		root = filepath.Dir(filepath.Dir(self))
	}
	root, e := filepath.Abs(root)
	if e != nil {
		return k, e
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		return k, e
	}
	k.Root = root
	k.Data = os.Getenv("ORCHESTRATOR_DATA")
	if k.Data == "" {
		k.Data = filepath.Join(root, "data")
	}
	k.Data, e = filepath.Abs(k.Data)
	if e != nil {
		return k, e
	}
	if e = readJSON(filepath.Join(root, "config.json"), &k.Config); e != nil {
		return k, e
	}
	if k.Config.Codex == "" {
		k.Config.Codex = "codex"
	}
	if k.Config.Mise == "" {
		k.Config.Mise = "mise"
	}
	if k.Config.Timeout == 0 {
		k.Config.Timeout = 1200
	}
	if k.Config.Timeout < 60 || k.Config.Timeout > 10800 {
		return k, errors.New("phase timeout must be 60–10800s")
	}
	for _, d := range []string{"tasks", "workspaces", "history"} {
		if e = os.MkdirAll(filepath.Join(k.Data, d), 0700); e != nil {
			return k, e
		}
	}
	return k, nil
}
func run(k Kit, a []string) error {
	if len(a) == 0 {
		return errors.New("usage: orchestrator add|plan <repo> <task> [base], list, board, show|diff|pause|resume|execute <id>, start, stop, doctor")
	}
	switch a[0] {
	case "add", "plan":
		if len(a) < 3 || len(a) > 4 {
			return errors.New("add|plan <repo> <description> [base-ref]")
		}
		ref := "HEAD"
		if len(a) == 4 {
			ref = a[3]
		}
		mode := "auto"
		if a[0] == "plan" {
			mode = "plan"
		}
		id, e := k.enqueue(a[1], a[2], ref, mode)
		if e != nil {
			return e
		}
		fmt.Println(id, "queued")
		return k.start()
	case "start":
		return k.start()
	case "stop":
		return os.WriteFile(filepath.Join(k.Data, "STOP"), nil, 0600)
	case "worker":
		return k.worker()
	case "prepare":
		cwd, e := os.Getwd()
		if e != nil {
			return e
		}
		id := filepath.Base(cwd)
		if cwd != k.work(id) {
			return errors.New("outside task workspace")
		}
		return k.prepare(id)
	case "app-server":
		return k.appServer()
	case "list":
		return k.board(false)
	case "board":
		return k.board(true)
	case "doctor":
		for track := range k.Config.Repositories {
			p, e := k.repo(track)
			if e != nil {
				return e
			}
			fmt.Println(track, p)
		}
		for _, cmd := range []string{"git", k.Config.Mise, k.Config.Codex} {
			if _, e := exec.LookPath(cmd); e != nil {
				return e
			}
		}
		if !exists(filepath.Join(k.Root, "upstream/elixir/bin/symphony")) {
			return errors.New("bootstrap Symphony with setup.sh")
		}
		fmt.Println("Configured local prerequisites present.")
		return nil
	}
	if len(a) != 2 {
		return errors.New("expected task id")
	}
	id := a[1]
	t, e := k.task(id)
	if e != nil {
		return e
	}
	switch a[0] {
	case "pause":
		return k.pause(id)
	case "resume":
		if e = k.resume(id); e != nil {
			return e
		}
		return k.start()
	case "execute":
		if e = k.promote(id); e != nil {
			return e
		}
		return k.start()
	case "diff":
		return k.diff(id)
	case "show":
		fmt.Printf("%s %s\n%s\nBase: %s (%s)\nWorkspace: %s\n", id, k.state(id), t.Description, t.Base, t.Ref, k.work(id))
		for _, p := range []string{k.path(id, ".review"), filepath.Join(k.hist(id), "status.json")} {
			if b, e := os.ReadFile(p); e == nil {
				fmt.Println(string(b))
			}
		}
		return nil
	}
	return errors.New("unknown command")
}
func main() {
	syscall.Umask(0077)
	k, e := loadKit()
	if e == nil {
		e = run(k, os.Args[1:])
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
