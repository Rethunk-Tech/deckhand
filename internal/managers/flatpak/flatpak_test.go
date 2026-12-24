package flatpak_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/flatpak"
)

func TestLatestUsesInstallationEqualsForCustomNames(t *testing.T) {
	bin := t.TempDir()
	capPath := filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\necho \"$*\" >> " + capPath + "\n" +
		"case \"$1\" in\n" +
		"list) printf 'org.x.App\\textra\\taaa\\n' ;;\n" +
		"remote-ls) printf 'app/org.x.App\\tbbb\\n' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "flatpak"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	m := flatpak.New()
	if _, err := m.Latest(t.Context(), manager.Pkg{
		Name: "extra/org.x.App", Version: "aaa",
		Meta: map[string]string{"ref": "org.x.App", "installation": "extra"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(capPath)
	if !strings.Contains(string(got), "--installation=extra") {
		t.Fatalf("argv = %q", got)
	}
}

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
	// flatpak runs as a subprocess, so the dial error arrives only as its stderr text.
	if err != nil && strings.Contains(err.Error(), "Could not connect to server") {
		t.Skip("remote unreachable: offline or network-isolated run")
	}
	if err != nil || !rel.Decided {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}

func TestOCIRemoteAndInfoDate(t *testing.T) {
	t.Parallel()
	urls := "fedora\toci+https://registry.fedoraproject.org\nflathub\thttps://dl.flathub.org/repo/\n"
	if !flatpak.OCIRemote(urls, "fedora") || flatpak.OCIRemote(urls, "flathub") {
		t.Error("OCIRemote must match only oci+ remotes")
	}
	if d := flatpak.InfoDate("  Commit: abc\n    Date: 2026-11-03 00:03:49 +0000\n"); d != "2026-11-03 00:03:49 +0000" {
		t.Errorf("InfoDate = %q", d)
	}
}
