package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const versionSymbol = "github.com/Olsh4u/symphony-local-orchestrator/internal/orchestrator.releaseVersion"

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func main() {
	version := flag.String("version", "", "explicit release version, such as v1.2.3")
	out := flag.String("out", "", "directory for archives and SHA256SUMS")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := packageOrch(*version, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func packageOrch(version, out string) error {
	if !versionPattern.MatchString(version) {
		return errors.New("-version must start with an ASCII letter or digit and contain only ASCII letters, digits, ., _, +, or -")
	}
	if out == "" {
		return errors.New("-out is required")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(out, ".package-orch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	binary := filepath.Join(stage, "orch")
	var names []string
	var sums strings.Builder
	// Iterate in archive name order so the manifest is sorted.
	for _, goos := range []string{"darwin", "linux"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false",
				"-ldflags", "-X "+versionSymbol+"="+version, "-o", binary, "./cmd/orch")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
			if output, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("build %s/%s: %w\n%s", goos, goarch, err, output)
			}
			name := fmt.Sprintf("orch_%s_%s_%s.tar.gz", version, goos, goarch)
			digest, err := writeArchive(filepath.Join(stage, name), binary)
			if err != nil {
				return fmt.Errorf("write %s: %w", name, err)
			}
			names = append(names, name)
			fmt.Fprintf(&sums, "%s  %s\n", digest, name)
		}
	}
	const manifest = "SHA256SUMS"
	if err := os.WriteFile(filepath.Join(stage, manifest), []byte(sums.String()), 0644); err != nil {
		return err
	}
	// Publish the manifest after its archives are in place.
	for _, name := range append(names, manifest) {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(out, name)); err != nil {
			return err
		}
	}
	return nil
}

func writeArchive(path, binary string) (string, error) {
	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	compressed := gzip.NewWriter(io.MultiWriter(file, digest))
	archive := tar.NewWriter(compressed)
	err = writeEntries(archive, binary)
	if err := errors.Join(err, archive.Close(), compressed.Close(), file.Close()); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func writeEntries(archive *tar.Writer, binary string) error {
	for _, entry := range []struct {
		name string
		path string
		mode int64
	}{
		{"bin/orch", binary, 0755},
		{"README.md", "README.md", 0644},
		{"LICENSE", "LICENSE", 0644},
		{"NOTICE", "NOTICE", 0644},
	} {
		data, err := os.ReadFile(entry.path)
		if err != nil {
			return err
		}
		if err := archive.WriteHeader(&tar.Header{
			Name:     entry.name,
			Typeflag: tar.TypeReg,
			Mode:     entry.mode,
			Size:     int64(len(data)),
			ModTime:  time.Unix(0, 0).UTC(),
		}); err != nil {
			return err
		}
		if _, err := archive.Write(data); err != nil {
			return err
		}
	}
	return nil
}
