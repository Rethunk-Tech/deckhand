package gomgr_test

import (
	"os/exec"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/gomgr"
)

func TestInstallPathMovesTheMajorSuffix(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ main, mod, target, want string }{
		{"github.com/a/b/cmd/x", "github.com/a/b", "v1.2.0", "github.com/a/b/cmd/x"},
		{"github.com/a/b/cmd/x", "github.com/a/b", "v2.0.0", "github.com/a/b/v2/cmd/x"},
		{"github.com/a/b/v2/cmd/x", "github.com/a/b/v2", "v3.1.0", "github.com/a/b/v3/cmd/x"},
	} {
		if got := gomgr.InstallPath(c.main, c.mod, c.target); got != c.want {
			t.Errorf("InstallPath(%s) = %s, want %s", c.target, got, c.want)
		}
	}
}

func TestInstalledAndLatestAgainstRealGo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	m := gomgr.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Name == "" || len(p.Bins) == 0 {
			t.Errorf("incomplete row %+v", p)
		}
	}
	if testing.Short() {
		return
	}
	// A public module with many releases; the proxy answers for it from anywhere.
	rel, err := m.Latest(t.Context(), manager.Pkg{Name: "golang.org/x/tools", Version: "v0.1.0"}, "v0.1.999999")
	if err != nil || rel.Target == "" || rel.Overall == "" {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}
