package uv_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

func TestParseUpgradeEnvShellAllAndSeveralNames(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(filepath.Join(dir, "default.target.wants"), 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("multi.service", "[Service]\nExecStart=/usr/bin/env uv tool upgrade a b\n")
	write("wrap.service", "[Service]\nExecStart=/bin/sh -c 'uv tool upgrade c'\n")
	write("all.service", "[Service]\nExecStart=-uv tool upgrade --all\n")
	for _, n := range []string{"multi.service", "wrap.service", "all.service"} {
		if err := os.Symlink(filepath.Join(dir, n), filepath.Join(dir, "default.target.wants", n)); err != nil {
			t.Fatal(err)
		}
	}
	pkgs := uv.New().Parse("a v1.0\nb v1.0\nc v1.0\nz v1.0\n")
	if len(pkgs) != 4 {
		t.Fatalf("pkgs = %+v", pkgs)
	}
	for _, p := range pkgs {
		if len(p.Flags) != 1 || p.Flags[0] != "self" {
			t.Errorf("%s flags = %v note %q", p.Name, p.Flags, p.Note)
		}
	}
	if !strings.Contains(pkgs[0].Note, "multi.service") || !strings.Contains(pkgs[2].Note, "wrap.service") {
		t.Errorf("notes = %q %q", pkgs[0].Note, pkgs[2].Note)
	}
}
