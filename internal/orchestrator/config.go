package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
type Kit struct {
	Root     string
	Data     string
	Config   Config
	Instance string
}

func loadKit() (Kit, error) {
	var k Kit
	root := os.Getenv("ORCHESTRATOR_ROOT")
	if root == "" {
		self, e := os.Executable()
		if e != nil {
			return k, e
		}
		// Bootstrap places the executable in <installation>/bin. An
		// independently installed binary can use ORCHESTRATOR_ROOT or run from
		// the installation directory.
		root = filepath.Dir(filepath.Dir(self))
		if !exists(filepath.Join(root, "config.json")) {
			cwd, e := os.Getwd()
			if e != nil {
				return k, e
			}
			root = cwd
		}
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
		return k, fmt.Errorf("load config.json: %w (run setup.sh or set ORCHESTRATOR_ROOT to your installation)", e)
	}
	return initializeKit(k)
}

func initializeKit(k Kit) (Kit, error) {
	var e error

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
