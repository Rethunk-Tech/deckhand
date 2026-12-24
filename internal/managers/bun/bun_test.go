package bun_test

import (
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/bun"
	"github.com/Rethunk-Tech/deckhand/internal/npmreg"
)

func TestParseTreeAndFilter(t *testing.T) {
	t.Parallel()
	pkgs := bun.New().Parse("/x node_modules (3 installed)\n├── @biomejs/biome@2.6.11\n└── prettier@3.10.3\n")
	if len(pkgs) != 2 || pkgs[0].Name != "@biomejs/biome" || pkgs[1].Version != "3.10.3" {
		t.Fatalf("Parse = %+v", pkgs)
	}
	all := map[string]json.RawMessage{"1.0.0": nil, "1.1.0": nil, "2.0.0-alpha.1": nil, "3.0.0": nil}
	if got := npmreg.Filter(all, "1.1.0", "1.0.0"); len(got) != 2 {
		t.Errorf("Filter = %v: want versions up to the latest tag, no prereleases", got)
	}
}

func TestParseBinsFollowBunInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BUN_INSTALL", home)
	t.Setenv("BUN_INSTALL_BIN", "")
	pkgs := bun.New().Parse("└── prettier@3.10.3\n")
	if len(pkgs) != 1 {
		t.Fatalf("Parse = %+v", pkgs)
	}
	if pkgs[0].Meta["pkgjson"] != filepath.Join(home, "install", "global", "node_modules", "prettier", "package.json") {
		t.Fatalf("pkgjson = %s", pkgs[0].Meta["pkgjson"])
	}
}

func TestInstalledAndLatestAgainstRealBun(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bun"); err != nil {
		t.Skip("no bun")
	}
	m := bun.New()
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
