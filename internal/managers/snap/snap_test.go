package snap_test

import (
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
