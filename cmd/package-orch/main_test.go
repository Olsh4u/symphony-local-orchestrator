package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackageOrch(t *testing.T) {
	root := filepath.Join("..", "..")
	packageOrch := func(args ...string) ([]byte, error) {
		cmd := exec.Command("go", append([]string{"run", "./cmd/package-orch"}, args...)...)
		cmd.Dir = root
		return cmd.CombinedOutput()
	}

	const version = "v1.2.3"
	first := filepath.Join(t.TempDir(), "release output")
	second := t.TempDir()
	for _, out := range []string{first, second} {
		if output, err := packageOrch("-version", version, "-out", out); err != nil {
			t.Fatalf("package %s: %v\n%s", version, err, output)
		}
	}
	for _, out := range []string{first, second} {
		entries, err := os.ReadDir(out)
		if err != nil || len(entries) != 5 {
			t.Fatalf("expected four archives and SHA256SUMS in %s, got %v (%v)", out, entries, err)
		}
	}

	var sums strings.Builder
	for _, goos := range []string{"darwin", "linux"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			name := fmt.Sprintf("orch_%s_%s_%s.tar.gz", version, goos, goarch)
			data := readFile(t, filepath.Join(first, name))
			if !bytes.Equal(data, readFile(t, filepath.Join(second, name))) {
				t.Fatalf("%s differs across builds", name)
			}
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
			inspectArchive(t, root, goos, goarch, data)
			t.Logf("%s reproduced byte-for-byte, with expected files and build settings", name)
		}
	}
	for _, out := range []string{first, second} {
		if got := string(readFile(t, filepath.Join(out, "SHA256SUMS"))); got != sums.String() {
			t.Fatalf("incorrect SHA256SUMS in %s:\n%s", out, got)
		}
	}

	t.Run("native", func(t *testing.T) {
		name := fmt.Sprintf("orch_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
		testNativeArchive(t, filepath.Join(first, name), version)
	})

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing version", nil},
		{"path in version", []string{"-version", "../escape"}},
		{"whitespace in version", []string{"-version", "v1.2.3 -X unsafe=x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "release")
			output, err := packageOrch(append([]string{"-out", out}, tc.args...)...)
			if err == nil || !strings.Contains(string(output), "-version") {
				t.Fatalf("expected a version error, got %v\n%s", err, output)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("invalid version should leave the output path absent, got %v", err)
			}
		})
	}
}

func inspectArchive(t *testing.T, root, goos, goarch string, data []byte) {
	t.Helper()
	gzipReader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	for _, entry := range []struct {
		name string
		mode int64
	}{
		{"bin/orch", 0755},
		{"README.md", 0644},
		{"LICENSE", 0644},
		{"NOTICE", 0644},
	} {
		header, err := reader.Next()
		if err != nil {
			t.Fatal(goos, goarch, entry.name, err)
		}
		if header.Name != entry.name || header.Typeflag != tar.TypeReg || header.Mode != entry.mode ||
			header.ModTime.Unix() != 0 || header.Uid != 0 || header.Gid != 0 || header.Uname != "" || header.Gname != "" {
			t.Fatalf("unexpected header for %s/%s %s: %+v", goos, goarch, entry.name, header)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if entry.name == "bin/orch" {
			info, err := buildinfo.Read(bytes.NewReader(content))
			if err != nil {
				t.Fatal(goos, goarch, err)
			}
			settings := make(map[string]string)
			for _, setting := range info.Settings {
				settings[setting.Key] = setting.Value
			}
			if settings["GOOS"] != goos || settings["GOARCH"] != goarch || settings["CGO_ENABLED"] != "0" {
				t.Fatalf("unexpected build settings for %s/%s: %v", goos, goarch, settings)
			}
		} else if !bytes.Equal(content, readFile(t, filepath.Join(root, entry.name))) {
			t.Fatalf("contents of %s differ from source", entry.name)
		}
	}
	if extra, err := reader.Next(); err != io.EOF {
		t.Fatalf("unexpected end of archive, entry %v, error %v", extra, err)
	}
}

func testNativeArchive(t *testing.T, archive, version string) {
	t.Helper()
	prefix := filepath.Join(t.TempDir(), "orch clean prefix")
	if err := os.Mkdir(prefix, 0755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	extractAndRun := func() {
		if output, err := exec.Command("tar", "-xzf", archive, "-C", prefix).CombinedOutput(); err != nil {
			t.Fatalf("extract native archive: %v\n%s", err, output)
		}
		for _, arg := range []string{"--version", "--help"} {
			cmd := exec.Command(filepath.Join(prefix, "bin", "orch"), arg)
			cmd.Dir = prefix
			cmd.Env = []string{"HOME=" + home}
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("orch %s: %v\n%s", arg, err, output)
			}
			if arg == "--version" && string(output) != "orch "+version+"\n" ||
				arg == "--help" && !bytes.Contains(output, []byte("Usage: orch ")) {
				t.Fatalf("unexpected orch %s output:\n%s", arg, output)
			}
			t.Logf("orch %s output:\n%s", arg, output)
		}
	}
	extractAndRun()

	config := filepath.Join(prefix, "config.json")
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("expected config to be absent before upgrade, got %v", err)
	}
	fixture := []byte("{\"synthetic\":true}\n")
	if err := os.WriteFile(config, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	extractAndRun()
	info, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 || !bytes.Equal(readFile(t, config), fixture) {
		t.Fatalf("synthetic config contents or permissions changed, mode %v", info.Mode())
	}
	t.Log("re-extraction preserved the synthetic config bytes and mode 0600")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
