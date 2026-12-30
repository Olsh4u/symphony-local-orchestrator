package orchestrator

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Olsh4u/symphony-local-orchestrator/internal/vault"
)

func instanceFixture(t *testing.T, parent, name string) (string, Config) {
	t.Helper()
	root := filepath.Join(parent, name)
	repo, vaultRoot := filepath.Join(root, "repo"), filepath.Join(root, "notes")
	for _, dir := range []string{repo, vaultRoot} {
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	cmd := func(args ...string) {
		t.Helper()
		if _, e := git(repo, args...); e != nil {
			t.Fatal(e)
		}
	}
	cmd("init", "-b", "main")
	if e := os.WriteFile(filepath.Join(repo, "fixture.txt"), []byte("synthetic fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd("add", ".")
	cmd("-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-m", "fixture")
	if e := os.WriteFile(filepath.Join(vaultRoot, "Index.md"), []byte("MARKER_"+name), 0600); e != nil {
		t.Fatal(e)
	}
	if e := writeJSON(filepath.Join(root, "vault-tracks.json"), map[string]any{"tracks": map[string][]string{"demo": {"Index.md"}}}); e != nil {
		t.Fatal(e)
	}
	models := map[string]Model{}
	for _, phase := range phases {
		models[phase] = Model{"fixture", "low"}
	}
	cfg := Config{Repositories: map[string]string{"demo": repo}, Vault: vaultRoot, Models: models, Timeout: 60, Codex: "true", Mise: "true"}
	if e := writeJSON(filepath.Join(root, "config.json"), cfg); e != nil {
		t.Fatal(e)
	}
	return root, cfg
}
func namedKit(t *testing.T, registry, name string) Kit {
	t.Helper()
	i, cfg, e := registeredInstance(registry, name)
	if e != nil {
		t.Fatal(e)
	}
	k, e := initializeKit(Kit{Root: i.Root, Data: i.Data, Config: cfg, Instance: name})
	if e != nil {
		t.Fatal(e)
	}
	return k
}
func contextText(t *testing.T, k Kit) string {
	t.Helper()
	v, e := vault.Open(k.Config.Vault, filepath.Join(k.Root, "vault-tracks.json"), false)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"context","arguments":{"track":"demo"}}}` + "\n")
	if e = v.Serve(in, &out); e != nil {
		t.Fatal(e)
	}
	return out.String()
}
func TestNamedInstancesSeparateQueuesAndVaults(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	alpha, _ := instanceFixture(t, root, "alpha")
	beta, _ := instanceFixture(t, root, "beta")
	registry := filepath.Join(root, "registry", "instances.json")
	if e = registerInstance(registry, "alpha", alpha, ""); e != nil {
		t.Fatal(e)
	}
	if e = registerInstance(registry, "beta", beta, filepath.Join(root, "beta-state")); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(registry)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("registry not owner-only", e)
	}
	if exists(filepath.Join(alpha, "data")) || exists(filepath.Join(root, "beta-state")) {
		t.Fatal("registration created task data")
	}
	a, b := namedKit(t, registry, "alpha"), namedKit(t, registry, "beta")
	if a.Data == b.Data || a.Config.Vault == b.Config.Vault || a.Config.Repositories["demo"] == b.Config.Repositories["demo"] {
		t.Fatal("instance scope shared")
	}
	for _, k := range []Kit{a, b} {
		id, e := k.enqueue("demo", "Isolated fixture "+k.Instance, "HEAD", "plan", "quick", k.Instance+" title")
		if e != nil {
			t.Fatal(e)
		}
		if ids := k.ids(); len(ids) != 1 || ids[0] != id {
			t.Fatal("unexpected queue", ids)
		}
		task, e := k.task(id)
		if e != nil || task.Title != k.Instance+" title" {
			t.Fatal(task, e)
		}
	}
	ca, cb := contextText(t, a), contextText(t, b)
	if !strings.Contains(ca, "MARKER_alpha") || strings.Contains(ca, "MARKER_beta") || !strings.Contains(cb, "MARKER_beta") || strings.Contains(cb, "MARKER_alpha") {
		t.Fatal("vault context crossed instance", ca, cb)
	}
	t.Setenv("ORCHESTRA_REGISTRY", registry)
	t.Setenv("ORCHESTRATOR_ROOT", beta)
	t.Setenv("ORCHESTRATOR_DATA", b.Data)
	t.Setenv("ORCHESTRA_INSTANCE", "")
	for _, args := range [][]string{{"--instance", "missing", "list"}, {"missing", "list"}, {"--instance", "list", "list"}, {"--instance", "", "list"}, {"Bad", "list"}} {
		if e = Run(args); e == nil {
			t.Fatal("unknown/reserved selection fell back", args)
		}
	}
	if e = Run([]string{"alpha", "list"}); e != nil {
		t.Fatal(e)
	}
	t.Setenv("ORCHESTRA_INSTANCE", "alpha")
	if e = Run([]string{"list"}); e == nil {
		t.Fatal("inherited mismatched data accepted")
	}
}
func TestInstanceRegistrationRejectsOverlapsAndScopeChanges(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	alpha, ac := instanceFixture(t, root, "alpha")
	beta, bc := instanceFixture(t, root, "beta")
	registry := filepath.Join(root, "instances.json")
	if e = registerInstance(registry, "alpha", alpha, ""); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(root, "alias")
	if e = os.Symlink(alpha, alias); e != nil {
		t.Fatal(e)
	}
	for _, item := range []struct{ name, root, data string }{
		{"alpha", beta, ""}, {"same", alpha, ""}, {"alias", alias, ""}, {"nested", alpha, filepath.Join(root, "other-data")}, {"overlapping-data", beta, filepath.Join(alpha, "data", "nested")}, {"own-repo", beta, filepath.Join(bc.Repositories["demo"], "local-data")},
	} {
		if e = registerInstance(registry, item.name, item.root, item.data); e == nil {
			t.Fatal("overlap accepted", item)
		}
	}
	// Separate checkout paths with the same git common directory are still shared.
	worktree := filepath.Join(beta, "worktree")
	if _, e = git(ac.Repositories["demo"], "worktree", "add", "-b", "fixture-worktree", worktree, "HEAD"); e != nil {
		t.Fatal(e)
	}
	originalRepo := bc.Repositories["demo"]
	bc.Repositories["demo"] = worktree
	if e = writeJSON(filepath.Join(beta, "config.json"), bc); e != nil {
		t.Fatal(e)
	}
	if e = registerInstance(registry, "shared-git", beta, ""); e == nil {
		t.Fatal("shared Git metadata accepted")
	}
	bc.Repositories["demo"] = originalRepo
	bc.Vault = ac.Vault
	if e = writeJSON(filepath.Join(beta, "config.json"), bc); e != nil {
		t.Fatal(e)
	}
	if e = registerInstance(registry, "shared-vault", beta, ""); e == nil {
		t.Fatal("shared vault accepted")
	}
	bc.Vault = filepath.Join(beta, "notes")
	if e = writeJSON(filepath.Join(beta, "config.json"), bc); e != nil {
		t.Fatal(e)
	}
	if e = registerInstance(registry, "beta", beta, ""); e != nil {
		t.Fatal(e)
	}
	bc.Repositories["demo"] = ac.Repositories["demo"]
	if e = writeJSON(filepath.Join(beta, "config.json"), bc); e != nil {
		t.Fatal(e)
	}
	if _, _, e = registeredInstance(registry, "beta"); e == nil {
		t.Fatal("changed registered scope accepted")
	}
	if e = os.Chmod(registry, 0644); e != nil {
		t.Fatal(e)
	}
	if _, _, e = registeredInstance(registry, "alpha"); e == nil {
		t.Fatal("insecure registry permissions accepted")
	}
}
func TestInstanceSelectionDoesNotShadowCommands(t *testing.T) {
	for _, tc := range []struct {
		args          []string
		name, command string
	}{
		{[]string{"add", "demo", "list"}, "", "add"}, {[]string{"instances", "list"}, "", "instances"}, {[]string{"--instance", "alpha", "list"}, "alpha", "list"}, {[]string{"alpha", "list"}, "alpha", "list"}, {[]string{"--instance=alpha", "doctor"}, "alpha", "doctor"},
	} {
		name, args, e := splitInstance(tc.args)
		if e != nil || name != tc.name || args[0] != tc.command {
			t.Fatal(fmt.Sprint(tc), name, args, e)
		}
	}
}

func TestDarwinCaseOnlyDataAliasRejected(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("conservative Darwin case-fold")
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	alpha, _ := instanceFixture(t, root, "alpha")
	beta, _ := instanceFixture(t, root, "beta")
	registry := filepath.Join(root, "instances.json")
	if e = registerInstance(registry, "alpha", alpha, filepath.Join(root, "State")); e != nil {
		t.Fatal(e)
	}
	if e = registerInstance(registry, "beta", beta, filepath.Join(root, "state")); e == nil {
		t.Fatal("case-only not-yet-created data alias accepted")
	}
	if !overlap(filepath.Join(root, "Root"), filepath.Join(root, "root", "child")) {
		t.Fatal("case-folded ancestor overlap missed")
	}
}
