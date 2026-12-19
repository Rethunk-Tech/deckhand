package dnf_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/dnf"
)

func TestParseAttributesVerificationErrorToItsRepo(t *testing.T) {
	t.Parallel()
	pkgs := dnf.Parse("Updating and loading repositories:\n Tailscale stable   100% |   4.4 KiB/s |\n>>> repomd.xml GPG signature verification error: Signing key not found\n" +
		"\nfd-find.x86_64   10.6.0-1.fc44   updates\n")
	if len(pkgs) != 2 || pkgs[0].Meta["next"] != "10.6.0-1.fc44" || pkgs[1].Name != "dnf" {
		t.Fatalf("Parse = %+v", pkgs)
	}
	if got := pkgs[1].Note; got != `repo "Tailscale stable": repomd.xml GPG signature verification error: Signing key not found` {
		t.Errorf("note = %q", got)
	}
	if pkgs[1].Meta["degraded"] == "" || pkgs[1].Meta["all_failed"] == "" {
		t.Errorf("the only repo failed: %+v", pkgs[1].Meta)
	}
	two := dnf.Parse(" A   100% | 1 KiB/s |\n>>> x verification error: k\n B   100% | 1 KiB/s |\n")
	if two[0].Meta["degraded"] == "" || two[0].Meta["all_failed"] != "" {
		t.Errorf("one of two repos failed: %+v", two[0].Meta)
	}
}
