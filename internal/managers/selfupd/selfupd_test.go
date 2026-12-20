package selfupd_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/selfupd"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func TestJudgeAndSelfUpdateSwitch(t *testing.T) {
	t.Parallel()
	r := selfupd.Judge(`{"current_version":"0.9.3","update_available":true,"message":"Update available: v0.9.3 → v1.1.0"}`, "0.9.3")
	if !r.Outdated || r.Target != "1.1.0" {
		t.Errorf("json = %+v", r)
	}
	if r := selfupd.Judge("latest is 1.2.0\n", "1.2.0"); r.Outdated {
		t.Errorf("equal = %+v", r)
	}
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{File: "/nonexistent.json", Key: "k"}, "/"); got != "unknown" {
		t.Errorf("SelfUpdateOn = %s", got)
	}
}

func TestSelfUpdateOnNestedTOML(t *testing.T) {
	f := filepath.Join(t.TempDir(), "tui.toml")
	if err := os.WriteFile(f, []byte("[upgrade]\nauto_install = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{File: f, Key: "upgrade.auto_install"}, "/"); got != "off" {
		t.Errorf("SelfUpdateOn = %s, want off", got)
	}
}

func TestInstalledBinsClaimsNamedBinaries(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	for _, b := range []string{"fx", "fy"} {
		if err := os.WriteFile(filepath.Join(bin, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	cfg := "[tool.fx]\nbins = [\"fx\", \"fy\", \"absent\"]\nversion = [\"sh\", \"-c\", \"echo 1.2.3\"]\n" +
		"[tool.gone]\nbins = [\"absent\"]\nversion = [\"sh\", \"-c\", \"echo 1.0\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "tools.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	pkgs, err := selfupd.NewAt(dir, "/").Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Version != "1.2.3" || len(pkgs[0].Bins) != 2 || pkgs[0].Paths["fy"] != filepath.Join(bin, "fy") {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
}

func TestVersionIgnoresTerminalStyling(t *testing.T) {
	t.Parallel()
	if got := selfupd.Version("Already up to date \x1b[1m(\x1b[0mv1.\x1b[1m1.0\x1b[0m\x1b[1m)\x1b[0m"); got != "1.1.0" {
		t.Errorf("Version = %q", got)
	}
}
