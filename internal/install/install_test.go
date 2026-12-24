package install_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/install"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func exe(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyMissingToolsAreInstalledPastAMissingPrerequisite(t *testing.T) {
	home, path := t.TempDir(), t.TempDir()
	t.Setenv("PATH", path)
	for _, v := range []string{"GOBIN", "UV_TOOL_BIN_DIR", "XDG_BIN_HOME", "BUN_INSTALL_BIN", "CARGO_HOME", "CARGO_INSTALL_ROOT", "BUN_INSTALL"} {
		t.Setenv(v, "")
	}
	exe(t, filepath.Join(path, "go"))
	exe(t, filepath.Join(path, "here"))
	exe(t, filepath.Join(home, ".local", "bin", "offpath"))
	var ran []string
	o := install.Options{
		Home:  home,
		Holds: hold.File{Holds: []hold.Hold{{Tool: "held", Skip: true}}},
		Exec: func(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
			if args[0] != "env" {
				ran = append(ran, name+" "+strings.Join(args, " "))
				exe(t, filepath.Join(path, "want"))
			}
			return "", nil
		},
	}
	list := map[string]tools.Install{
		"here": {Go: "x/here"}, "offpath": {Go: "x/offpath"}, "held": {Go: "x/held"},
		"nouv": {UV: "nouv"}, "want": {Go: "x/want"}, "wrongname": {Go: "x/other"},
	}
	var out strings.Builder
	o.DryRun = true
	if n := install.Run(t.Context(), &out, list, o); n != 3 || len(ran) != 0 {
		t.Fatalf("dry run: missing %d, ran %v\n%s", n, ran, out.String())
	}
	out.Reset()
	o.DryRun = false
	n := install.Run(t.Context(), &out, list, o)
	if got := strings.Join(ran, ";"); n != 2 || got != "go install x/want@latest;go install x/other@latest" {
		t.Fatalf("missing %d, ran %q\n%s", n, got, out.String())
	}
	for _, want := range []string{"want: installed\n", "nouv: needs uv; get it with: curl", "wrongname: failed", "held: held", "offpath: present at"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestReleaseLandsOnlyWithItsPinnedChecksum(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	bin := filepath.Join(home, ".local", "bin")
	sum := sha256.Sum256([]byte("good"))
	o := install.Options{Home: home, Fetch: func(_ context.Context, url string) (io.ReadCloser, error) {
		if url != "https://github.com/o/r/releases/download/v1.2.3/a" {
			t.Errorf("url %s", url)
		}
		return io.NopCloser(strings.NewReader("good")), nil
	}}
	rel := tools.Release{Repo: "o/r", Version: "1.2.3", Asset: "a", SHA256: strings.Repeat("0", 64)}
	list := map[string]tools.Install{"tool": {Release: &rel}}
	var out strings.Builder
	if n := install.Run(t.Context(), &out, list, o); n != 1 || !strings.Contains(out.String(), "checksum mismatch") {
		t.Fatalf("mismatch: missing %d\n%s", n, out.String())
	}
	if left, err := os.ReadDir(bin); err != nil || len(left) != 0 {
		t.Fatalf("a mismatch left %v, %v", left, err)
	}
	rel.SHA256 = hex.EncodeToString(sum[:])
	if n := install.Run(t.Context(), &out, list, o); n != 0 {
		t.Fatalf("missing %d\n%s", n, out.String())
	}
	fi, err := os.Stat(filepath.Join(bin, "tool"))
	if left, _ := os.ReadDir(bin); err != nil || fi.Mode().Perm() != 0o755 || len(left) != 1 {
		t.Fatalf("installed %v, %v, dir %v", fi, err, left)
	}
}
