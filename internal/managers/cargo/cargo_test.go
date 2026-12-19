package cargo_test

import (
	"os/exec"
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
	if err != nil || rel.Overall == "" {
		t.Errorf("Latest(%s) = %+v, %v", pkgs[0].Name, rel, err)
	}
}

func TestUpdateArgsDefaultsToBinstall(t *testing.T) {
	t.Parallel()
	args := cargo.New().UpdateArgs(manager.Pkg{Name: "no-such-crate-in-receipt"}, "1.2.3")
	if args[1] != "binstall" || args[len(args)-1] != "no-such-crate-in-receipt@1.2.3" {
		t.Errorf("args = %v", args)
	}
}
