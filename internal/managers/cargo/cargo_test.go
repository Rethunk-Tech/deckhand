package cargo_test

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/cargo"
)

func TestParseListShape(t *testing.T) {
	t.Parallel()
	pkgs := cargo.New().Parse("just v1.59.0:\n    just\nheft v0.13.0 (/src/heft):\n    heft\n    heft-x\n")
	if len(pkgs) != 2 || pkgs[0].Name != "just" || pkgs[1].Meta["source"] != "/src/heft" || len(pkgs[1].Bins) != 2 {
		t.Fatalf("Parse = %+v", pkgs)
	}
}

func TestParseBinsFollowCargoInstallRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CARGO_INSTALL_ROOT", root)
	pkgs := cargo.New().Parse("just v1.59.0:\n    just\n")
	if pkgs[0].Paths["just"] != filepath.Join(root, "bin", "just") {
		t.Fatalf("path = %s", pkgs[0].Paths["just"])
	}
}

func TestInstalledAndLatestAgainstRealCargo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("no cargo")
	}
	m := cargo.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if testing.Short() || len(pkgs) == 0 {
		return
	}
	rel, err := m.Latest(t.Context(), pkgs[0], "")
	if opErr := (*net.OpError)(nil); errors.As(err, &opErr) && opErr.Op == "dial" {
		t.Skip("registry unreachable: offline or network-isolated run")
	}
	if err != nil || rel.Overall == "" {
		t.Errorf("Latest(%s) = %+v, %v", pkgs[0].Name, rel, err)
	}
}

func TestUpdateArgsBinstallOrCargoInstall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	pkg := manager.Pkg{Name: "no-such-crate-in-receipt"}
	if args := cargo.New().UpdateArgs(pkg, "1.2.3"); strings.Join(args, " ") != "cargo install no-such-crate-in-receipt@1.2.3" {
		t.Errorf("without binstall = %v", args)
	}
	if err := os.WriteFile(filepath.Join(dir, "cargo-binstall"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if args := cargo.New().UpdateArgs(pkg, "1.2.3"); args[1] != "binstall" || args[len(args)-1] != "no-such-crate-in-receipt@1.2.3" {
		t.Errorf("with binstall = %v", args)
	}
}

func TestIndexPath(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"a": "1/a", "ab": "2/ab", "abc": "3/a/abc", "Cargo-Audit": "ca/rg/cargo-audit"} {
		if got := cargo.IndexPath(in); got != want {
			t.Errorf("IndexPath(%q) = %q, want %q", in, got, want)
		}
	}
}
