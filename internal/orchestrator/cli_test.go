package orchestrator

import (
	"path/filepath"
	"testing"
)

func TestHelpAndVersionWithoutConfig(t *testing.T) {
	t.Setenv("ORCHESTRATOR_ROOT", filepath.Join(t.TempDir(), "missing"))
	for _, args := range [][]string{nil, {"--help"}, {"--version"}} {
		if err := Run(args); err != nil {
			t.Fatal(args, err)
		}
	}
}
