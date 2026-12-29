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
	cfg += "[tool.broken]\nbins = [\"fy\"]\nversion = [\"sh\", \"-c\", \"exit 3\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "tools.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	pkgs, err = selfupd.NewAt(dir, "/").Installed(t.Context())
	if err != nil || len(pkgs) != 2 || pkgs[0].Name != "broken" || pkgs[0].Flags[0] != "lookup-failed" || pkgs[1].Version != "1.2.3" {
		t.Fatalf("a broken version command = %+v, %v", pkgs, err)
	}
}

func TestVersionIgnoresTerminalStyling(t *testing.T) {
	t.Parallel()
	if got := selfupd.Version("Already up to date \x1b[1m(\x1b[0mv1.\x1b[1m1.0\x1b[0m\x1b[1m)\x1b[0m"); got != "1.1.0" {
		t.Errorf("Version = %q", got)
	}
}

func TestSelfUpdateAlwaysAndDisableEnv(t *testing.T) {
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{Always: true}, "/"); got != "on" {
		t.Errorf("always = %s", got)
	}
	t.Setenv("DECKHAND_TEST_NO_UPDATE", "")
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{DisableEnv: "DECKHAND_TEST_NO_UPDATE"}, "/"); got != "on" {
		t.Errorf("unset disable env = %s", got)
	}
	t.Setenv("DECKHAND_TEST_NO_UPDATE", "true")
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{DisableEnv: "DECKHAND_TEST_NO_UPDATE"}, "/"); got != "off" {
		t.Errorf("set disable env = %s", got)
	}
}

func TestBuiltinEntryAppliesOnlyToTheMakersInstall(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	native := filepath.Join(home, ".local", "share", "claude", "versions", "2.0.0")
	other := filepath.Join(home, "elsewhere", "codex")
	for _, p := range []string{native, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho 2.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"claude": native, "codex": other} {
		if err := os.Symlink(to, filepath.Join(bin, link)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("DISABLE_AUTOUPDATER", "")
	pkgs, err := selfupd.NewAt(t.TempDir(), home).Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Name != "claude" || pkgs[0].Version != "2.0.0" || pkgs[0].Meta["self_update"] != "on" {
		t.Fatalf("%+v %v", pkgs, err)
	}
}
