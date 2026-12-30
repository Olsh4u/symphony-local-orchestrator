package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
)

// Instance owns configuration and state, not a separate model account or OS
// security boundary. Ownership paths are explicit and frozen at registration.
type Instance struct {
	Root         string            `json:"root"`
	Data         string            `json:"data"`
	Repositories map[string]string `json:"repositories"`
	GitDirs      map[string]string `json:"git_dirs"`
	Vault        string            `json:"vault,omitempty"`
}
type instanceRegistry map[string]Instance

var instanceName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,31}$")
var publicCommands = map[string]bool{
	"add": true, "plan": true, "execute": true, "rework": true, "pause": true, "resume": true,
	"show": true, "diff": true, "list": true, "board": true, "start": true, "stop": true,
	"doctor": true, "help": true, "version": true, "--help": true, "-h": true, "--version": true,
}

func reservedInstanceName(name string) bool {
	return publicCommands[name] || name == "instances" || name == "worker" || name == "prepare" || name == "app-server" || name == "vault-mcp"
}
func validInstanceName(name string) bool {
	return instanceName.MatchString(name) && !reservedInstanceName(name)
}
func splitInstance(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", args, nil
	}
	name := ""
	if args[0] == "--instance" {
		if len(args) < 3 {
			return "", nil, errors.New("usage: orch --instance <name> <command>")
		}
		name, args = args[1], args[2:]
		if name == "" {
			return "", nil, errors.New("missing instance name")
		}
	} else if strings.HasPrefix(args[0], "--instance=") {
		if len(args) < 2 {
			return "", nil, errors.New("missing instance command")
		}
		name, args = strings.TrimPrefix(args[0], "--instance="), args[1:]
		if name == "" {
			return "", nil, errors.New("missing instance name")
		}
	} else if len(args) > 1 && !reservedInstanceName(args[0]) && publicCommands[args[1]] {
		name, args = args[0], args[1:]
	}
	if name != "" && !validInstanceName(name) {
		return "", nil, errors.New("invalid or reserved instance name")
	}
	return name, args, nil
}
func registryPath() (string, error) {
	if p := os.Getenv("ORCHESTRA_REGISTRY"); p != "" {
		return filepath.Abs(p)
	}
	config, e := os.UserConfigDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(config, "Orchestra", "instances.json"), nil
}

// Resolve all existing ancestors, including symlinks. A not-yet-created data
// directory can be registered without creating or touching its future state.
func canonicalDir(p string, allowMissing bool) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("empty directory path")
	}
	p, e := filepath.Abs(p)
	if e != nil {
		return "", e
	}
	var suffix []string
	for {
		_, e = os.Lstat(p)
		if e == nil {
			break
		}
		if !allowMissing || !os.IsNotExist(e) {
			return "", e
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", e
		}
		suffix = append(suffix, filepath.Base(p))
		p = parent
	}
	real, e := filepath.EvalSymlinks(p)
	if e != nil {
		return "", e
	}
	info, e := os.Stat(real)
	if e != nil {
		return "", e
	}
	if !info.IsDir() {
		return "", errors.New("instance path must be a directory")
	}
	for i := len(suffix) - 1; i >= 0; i-- {
		real = filepath.Join(real, suffix[i])
	}
	return filepath.Clean(real), nil
}
func below(a, b string) bool {
	// Default macOS volumes may be case-insensitive; reject case-only aliases
	// conservatively even when a particular volume happens to be sensitive.
	if runtime.GOOS == "darwin" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	rel, e := filepath.Rel(a, b)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func overlap(a, b string) bool { return a != "" && b != "" && (below(a, b) || below(b, a)) }
func (i Instance) paths() []string {
	p := []string{i.Root, i.Data}
	if i.Vault != "" {
		p = append(p, i.Vault)
	}
	for _, repo := range i.Repositories {
		p = append(p, repo)
	}
	for _, dir := range i.GitDirs {
		p = append(p, dir)
	}
	return p
}
func (i Instance) conflict(j Instance) bool {
	for _, a := range i.paths() {
		for _, b := range j.paths() {
			if overlap(a, b) {
				return true
			}
		}
	}
	return false
}
func resolveInstance(root, data string) (Instance, Config, error) {
	var i Instance
	var cfg Config
	var e error
	i.Root, e = canonicalDir(root, false)
	if e != nil {
		return i, cfg, e
	}
	if data == "" {
		data = filepath.Join(i.Root, "data")
	}
	i.Data, e = canonicalDir(data, true)
	if e != nil {
		return i, cfg, e
	}
	if below(i.Data, i.Root) {
		return i, cfg, errors.New("data directory cannot equal or contain the installation root")
	}
	configPath := filepath.Join(i.Root, "config.json")
	info, e := os.Lstat(configPath)
	if e != nil || !info.Mode().IsRegular() {
		return i, cfg, errors.New("instance requires a regular config.json in its installation root")
	}
	if e = readJSON(configPath, &cfg); e != nil {
		return i, cfg, e
	}
	if len(cfg.Repositories) == 0 {
		return i, cfg, errors.New("configure at least one existing repository before registration")
	}
	i.GitDirs = map[string]string{}
	for track, p := range cfg.Repositories {
		if !filepath.IsAbs(p) {
			return i, cfg, fmt.Errorf("repository %s must be an absolute directory", track)
		}
		p, e = canonicalDir(p, false)
		if e != nil {
			return i, cfg, fmt.Errorf("repository %s: %w", track, e)
		}
		if overlap(i.Data, p) {
			return i, cfg, errors.New("instance data cannot overlap a configured repository")
		}
		top, e := git(p, "rev-parse", "--show-toplevel")
		if e != nil || top != p {
			return i, cfg, fmt.Errorf("repository %s is not an existing Git root", track)
		}
		common, e := git(p, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if e != nil {
			return i, cfg, e
		}
		common, e = canonicalDir(common, false)
		if e != nil {
			return i, cfg, e
		}
		if overlap(i.Data, common) {
			return i, cfg, errors.New("instance data cannot overlap repository Git metadata")
		}
		i.GitDirs[track] = common
		cfg.Repositories[track] = p
	}
	if cfg.Vault != "" {
		if !filepath.IsAbs(cfg.Vault) {
			return i, cfg, errors.New("vault must be an absolute directory")
		}
		cfg.Vault, e = canonicalDir(cfg.Vault, false)
		if e != nil {
			return i, cfg, e
		}
		if overlap(i.Data, cfg.Vault) {
			return i, cfg, errors.New("instance data cannot overlap its vault")
		}
	}
	i.Repositories = cfg.Repositories
	i.Vault = cfg.Vault
	return i, cfg, nil
}
func readRegistry(path string) (instanceRegistry, error) {
	registry := instanceRegistry{}
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return registry, nil
	}
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("instance registry must be a regular owner-only file (0600)")
	}
	if e = readJSON(path, &registry); e != nil || registry == nil {
		return nil, errors.New("invalid instance registry")
	}
	names := []string{}
	for name, i := range registry {
		if !validInstanceName(name) || len(i.Repositories) == 0 || len(i.GitDirs) != len(i.Repositories) {
			return nil, errors.New("invalid instance registration")
		}
		for _, p := range i.paths() {
			if !filepath.IsAbs(p) || p != filepath.Clean(p) {
				return nil, errors.New("noncanonical registry path")
			}
		}
		for _, other := range names {
			if i.conflict(registry[other]) {
				return nil, fmt.Errorf("registered instances %s and %s overlap", name, other)
			}
		}
		names = append(names, name)
	}
	return registry, nil
}
func registerInstance(path, name, root, data string) error {
	if !validInstanceName(name) {
		return errors.New("invalid or reserved instance name")
	}
	i, _, e := resolveInstance(root, data)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	lockPath := path + ".lock"
	if info, e := os.Lstat(lockPath); e == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0) {
		return errors.New("invalid registry lock")
	}
	lock, e := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	registry, e := readRegistry(path)
	if e != nil {
		return e
	}
	if _, exists := registry[name]; exists {
		return errors.New("instance name already registered")
	}
	for other, owned := range registry {
		if i.conflict(owned) {
			return fmt.Errorf("instance paths overlap registered instance %s", other)
		}
	}
	registry[name] = i
	return writeJSON(path, registry) // same-directory temp file and atomic rename, mode 0600
}
func registeredInstance(path, name string) (Instance, Config, error) {
	var zero Instance
	var cfg Config
	if !validInstanceName(name) {
		return zero, cfg, errors.New("invalid or reserved instance name")
	}
	registry, e := readRegistry(path)
	if e != nil {
		return zero, cfg, e
	}
	saved, ok := registry[name]
	if !ok {
		return zero, cfg, fmt.Errorf("unknown instance %q; run orch instances list", name)
	}
	current, cfg, e := resolveInstance(saved.Root, saved.Data)
	if e != nil {
		return zero, cfg, e
	}
	if !reflect.DeepEqual(saved, current) {
		return zero, cfg, errors.New("registered ownership changed; stop the instance and review its registered root/data/repository/vault paths")
	}
	return current, cfg, nil
}
func manageInstances(args []string) error {
	path, e := registryPath()
	if e != nil {
		return e
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		registry, e := readRegistry(path)
		if e != nil {
			return e
		}
		names := []string{}
		for name := range registry {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			i := registry[name]
			fmt.Printf("%s  root: %s  data: %s\n", name, i.Root, i.Data)
		}
		if len(names) == 0 {
			fmt.Println("No registered instances.")
		}
		return nil
	case (len(args) == 3 || len(args) == 4) && args[0] == "add":
		data := ""
		if len(args) == 4 {
			data = args[3]
		}
		if e = registerInstance(path, args[1], args[2], data); e != nil {
			return e
		}
		fmt.Println("Registered instance", args[1])
		return nil
	default:
		return errors.New("usage: orch instances list | add <name> <existing-root> [data-root]")
	}
}
