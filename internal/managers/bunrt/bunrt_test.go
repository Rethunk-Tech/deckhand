package bunrt_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/bunrt"
)

func TestInstalledReadsBunVersionAndPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bun")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 1.3.4\n"), 0o700); err != nil { //nolint:gosec // G306: a fake executable for PATH
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	m := bunrt.New()
	if !m.Detect() {
		t.Error("Detect: bun is on PATH")
	}
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Version != "1.3.4" || pkgs[0].Paths["bun"] != bin {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
}

func TestInstalledWithoutBunFails(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := bunrt.New()
	if m.Detect() {
		t.Error("Detect: no bun on PATH")
	}
	if _, err := m.Installed(t.Context()); err == nil {
		t.Error("Installed must fail without bun")
	}
}
