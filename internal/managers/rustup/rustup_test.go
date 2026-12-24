package rustup_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/rustup"
)

func TestBuildJoinsListAndCheck(t *testing.T) {
	t.Parallel()
	m := rustup.New()
	chk := rustup.ParseCheck("stable-x86_64-unknown-linux-gnu - Update available : 1.100.1 (abc 2026-11-25) -> 1.101.0 (def 2026-12-20)\n" +
		"nightly-x86_64-unknown-linux-gnu - up to date: 1.103.0-nightly (f80 2026-12-18)\nrustup - up to date : 1.29.4\n")
	pkgs := m.Build("stable-x86_64-unknown-linux-gnu (active, default)\nnightly-x86_64-unknown-linux-gnu\n1.100.1-x86_64-unknown-linux-gnu\n", chk)
	if len(pkgs) != 4 {
		t.Fatalf("pkgs = %+v", pkgs)
	}
	if s := pkgs[0]; s.Name != "stable" || s.Meta["outdated"] == "" || s.Meta["latest"] != "1.101.0" {
		t.Errorf("stable = %+v", s)
	}
	if n := pkgs[1]; len(n.Flags) != 1 || n.Flags[0] != "nightly" || n.Meta["outdated"] != "" {
		t.Errorf("nightly = %+v", n)
	}
	if p := pkgs[2]; p.Version != "1.100.1" || p.Flags[0] != "pinned" {
		t.Errorf("pinned = %+v", p)
	}
}

func TestLowercaseCheckAndFailedCheck(t *testing.T) {
	t.Parallel()
	m := rustup.New()
	chk := rustup.ParseCheck("stable-x86_64-unknown-linux-gnu - update available : 1.100.1 (abc 2026-11-25) -> 1.101.0 (def 2026-12-20)\n")
	if v := m.Build("stable-x86_64-unknown-linux-gnu\n", chk)[0]; v.Meta["outdated"] == "" || v.Meta["latest"] != "1.101.0" {
		t.Errorf("lowercase line not parsed: %+v", v)
	}
	pkgs := m.Build("stable-x86_64-unknown-linux-gnu\n1.100.1-x86_64-unknown-linux-gnu\n", nil)
	if s := pkgs[0]; len(s.Flags) != 0 || s.Meta["degraded"] == "" {
		t.Errorf("channel after failed check = %+v", s)
	}
	if p := pkgs[1]; len(p.Flags) != 1 || p.Flags[0] != "pinned" {
		t.Errorf("version toolchain = %+v", p)
	}
}

func TestRustupBinFollowsCargoHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CARGO_HOME", home)
	chk := rustup.ParseCheck("rustup - up to date : 1.29.4\n")
	pkgs := rustup.New().Build("", chk)
	if pkgs[0].Paths["rustup"] != filepath.Join(home, "bin", "rustup") {
		t.Fatalf("path = %s", pkgs[0].Paths["rustup"])
	}
}

func TestInstalledAgainstRealRustup(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("rustup"); err != nil {
		t.Skip("no rustup")
	}
	pkgs, err := rustup.New().Installed(t.Context())
	if err != nil || len(pkgs) == 0 {
		t.Fatalf("Installed = %v, %v", pkgs, err)
	}
}
