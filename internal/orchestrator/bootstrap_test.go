package orchestrator

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapTrackerPatch(t *testing.T) {
	script, e := filepath.Abs("../../patch-tracker.sh")
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "tracker.ex")
	original := "defmodule Tracker do\n    \"memory\" => SymphonyElixir.Tracker.Memory\nend\n"
	if e = os.WriteFile(file, []byte(original), 0600); e != nil {
		t.Fatal(e)
	}
	for n := 0; n < 2; n++ {
		b, e := exec.Command(script, file).CombinedOutput()
		if e != nil {
			t.Fatalf("patch %d: %v: %s", n, e, b)
		}
	}
	b, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	expected := strings.Replace(original, "    \"memory\"", "    \"local\" => SymphonyElixir.Tracker.Local,\n    \"memory\"", 1)
	if string(b) != expected {
		t.Fatal("patch changed unintended content", string(b))
	}
	broken := filepath.Join(t.TempDir(), "tracker.ex")
	if e = os.WriteFile(broken, []byte("unexpected\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = exec.Command(script, broken).Run(); e == nil {
		t.Fatal("unexpected input accepted")
	}
	b, e = os.ReadFile(broken)
	if e != nil || string(b) != "unexpected\n" {
		t.Fatal("unexpected input was modified", e)
	}
}
