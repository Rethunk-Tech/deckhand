package snap_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/snap"
)

func TestParseMarksPendingRefresh(t *testing.T) {
	t.Parallel()
	pkgs := snap.Parse("Name Version Rev\ncore24 20261022 2307\nngrok 3.39 1\n", "Name Version Rev\ncore24 20261106 2322\n")
	if len(pkgs) != 2 || pkgs[0].Meta["next"] != "20261106" || pkgs[1].Meta["next"] != "" {
		t.Fatalf("Parse = %+v", pkgs)
	}
}

func TestInstalledWithNothingToRefresh(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = list ]; then printf 'Name Version Rev\\ncore24 20261022 2307\\n'; else echo 'All snaps up to date.' >&2; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "snap"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := snap.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) != 1 {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
	if rel, _ := m.Latest(t.Context(), pkgs[0], ""); rel.Outdated || rel.Overall != "20261022" {
		t.Errorf("Latest = %+v", rel)
	}
}
