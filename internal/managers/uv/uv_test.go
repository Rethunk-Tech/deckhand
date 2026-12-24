package uv_test

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

func TestPEP440Order(t *testing.T) {
	t.Parallel()
	m := uv.New()
	order := []string{"1.0.dev1", "1.0a1", "1.0b2", "1.0rc1", "1.0", "1.0.post1", "1.1"}
	for i := 1; i < len(order); i++ {
		if c, ok := m.Compare(order[i-1], order[i]); !ok || c >= 0 {
			t.Errorf("%s should sort before %s (%d, %v)", order[i-1], order[i], c, ok)
		}
	}
	if c, _ := m.Compare("1.0", "1.0.0"); c != 0 {
		t.Error("trailing zeros are equal")
	}
	if _, ok := m.Compare("1.0", "nonsense"); ok {
		t.Error("garbage is unorderable")
	}
	for cur, want := range map[string]string{"0.17.8": "0.18.dev0", "2.3.1": "3.dev0"} {
		if got, _ := m.Ceiling(cur); got != want {
			t.Errorf("Ceiling(%s) = %q, want %q", cur, got, want)
		}
	}
}

func TestInstalledAndLatestAgainstRealUV(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("no uv")
	}
	m := uv.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Name == "" || p.Version == "" || len(p.Bins) == 0 {
			t.Errorf("incomplete row %+v", p)
		}
	}
	if testing.Short() || len(pkgs) == 0 {
		return
	}
	for _, p := range pkgs {
		if len(p.Flags) > 0 {
			continue // A git-sourced tool has no PyPI page.
		}
		rel, err := m.Latest(t.Context(), p, "")
		if opErr := (*net.OpError)(nil); errors.As(err, &opErr) && opErr.Op == "dial" {
			t.Skip("registry unreachable: offline or network-isolated run")
		}
		if err != nil || rel.Overall == "" {
			t.Errorf("Latest(%s) = %+v, %v", p.Name, rel, err)
		}
		return
	}
}

func TestUpdateArgsRebuildEveryReceiptRequirement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".local", "share", "uv", "tools", "t")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	receipt := func(with string) {
		rec := "[tool]\nrequirements = [{ name = \"t\", extras = [\"cli\"] }, " + with + "]\n"
		if err := os.WriteFile(filepath.Join(dir, "uv-receipt.toml"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := manager.Pkg{Name: "t", Version: "1.0", Meta: map[string]string{"hold_max": "2.0"}}
	receipt(`{ name = "httpx", extras = ["http2"], specifier = ">=0.27" }, { name = "plug", git = "https://example.test/plug?rev=main&subdirectory=py" }`)
	args, err := uv.New().UpdateArgs(p, "1.1", "2.0")
	want := "uv tool install -U --with httpx[http2]>=0.27 --with plug @ git+https://example.test/plug@main#subdirectory=py t[cli]==1.1"
	if got := strings.Join(args, " "); err != nil || got != want {
		t.Errorf("args = %q, %v", got, err)
	}
	receipt(`{ name = "local", editable = "/src/local" }`)
	if args, err := uv.New().UpdateArgs(p, "1.1", "2.0"); err == nil {
		t.Errorf("an editable extra cannot be rebuilt: %v", args)
	}
}

func TestParseBinsFollowUVToolBinDir(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("UV_TOOL_BIN_DIR", bin)
	pkgs := uv.New().Parse("ruff v0.1.0\n- ruff\n")
	if pkgs[0].Paths["ruff"] != filepath.Join(bin, "ruff") {
		t.Fatalf("path = %s", pkgs[0].Paths["ruff"])
	}
}

func TestParseFlagsPackagesAnEnabledUserUnitUpgrades(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(filepath.Join(dir, "timers.target.wants"), 0o750); err != nil {
		t.Fatal(err)
	}
	unit := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unit("a-upgrade.service", "[Service]\nExecStart=/home/u/.local/bin/uv tool upgrade a-ai\n")
	unit("a-upgrade.timer", "[Timer]\nOnCalendar=daily\n")
	unit("b-upgrade.service", "[Service]\nExecStart=uv tool upgrade b\n") // Never enabled.
	if err := os.Symlink(filepath.Join(dir, "a-upgrade.timer"), filepath.Join(dir, "timers.target.wants", "a-upgrade.timer")); err != nil {
		t.Fatal(err)
	}
	pkgs := uv.New().Parse("a-ai v1.0\n- a\nb v1.0\n- b\n")
	if len(pkgs) != 2 || len(pkgs[0].Flags) != 1 || pkgs[0].Flags[0] != "self" || !strings.Contains(pkgs[0].Note, "a-upgrade.timer") {
		t.Errorf("a-ai must be self via its timer: %+v", pkgs[0])
	}
	if len(pkgs[1].Flags) != 0 {
		t.Errorf("a disabled unit must not flag: %+v", pkgs[1])
	}
}
