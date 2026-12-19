package flatpak_test

import (
	"os/exec"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/flatpak"
)

func TestParseKeysByInstallation(t *testing.T) {
	t.Parallel()
	pkgs := flatpak.Parse("org.x.Platform/x86_64/26.08\tsystem\taaa\norg.x.Platform/x86_64/26.08\tuser\tbbb\n")
	if len(pkgs) != 2 || pkgs[0].Name != "system/org.x.Platform/x86_64/26.08" || pkgs[1].Version != "bbb" {
		t.Fatalf("Parse = %+v", pkgs)
	}
}

func TestInstalledAndLatestAgainstRealFlatpak(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("flatpak"); err != nil {
		t.Skip("no flatpak")
	}
	m := flatpak.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) == 0 {
		t.Fatalf("Installed = %d, %v", len(pkgs), err)
	}
	if testing.Short() {
		return
	}
	rel, err := m.Latest(t.Context(), pkgs[0], "")
	if err != nil || !rel.Decided {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}
