package registry_test

import (
	"slices"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/registry"
)

func TestAllClaimOrder(t *testing.T) {
	t.Parallel()
	want := []string{
		"clone", "go", "cargo", "rustup", "uv", "bun", "bunrt", "gotc",
		"brew", "flatpak", "snap", "dnf", "lpf", "aur", "dotnet", "npm", "android", "self", "appimage", "unowned",
	}
	var got []string
	for _, m := range registry.All() {
		got = append(got, m.ID())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("All IDs = %v, want %v", got, want)
	}
}
