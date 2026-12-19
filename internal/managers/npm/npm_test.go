package npm_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/npm"
)

func TestPrefixesFollowPathAndSkipOtherManagersTrees(t *testing.T) {
	root := t.TempDir()
	mine, brewed := filepath.Join(root, "mine"), filepath.Join(root, "brew")
	for _, p := range []string{mine, brewed} {
		if err := os.MkdirAll(filepath.Join(p, "bin"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(p, "lib", "node_modules", "pkg"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	pj := `{"name":"pkg","version":"1.2.3","bin":{"pk":"x.js"}}`
	if err := os.WriteFile(filepath.Join(mine, "lib", "node_modules", "pkg", "package.json"), []byte(pj), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(mine, "bin")+":"+filepath.Join(brewed, "bin"))
	m := npm.New(func() []string { return []string{brewed} })
	if got := m.Prefixes(); len(got) != 1 || got[0] != filepath.Join(mine, "lib", "node_modules") {
		t.Fatalf("Prefixes = %v", got)
	}
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Version != "1.2.3" || pkgs[0].Bins[0] != "pk" {
		t.Errorf("Installed = %+v, %v", pkgs, err)
	}
}
