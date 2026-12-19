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
}
