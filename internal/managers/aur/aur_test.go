package aur_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/aur"
)

func TestParseForeign(t *testing.T) {
	t.Parallel()
	pkgs := aur.ParseForeign("yay-bin 12.4.2-1\nyay-bin-debug 12.4.2-1\nlone-debug 1-1\nparu 1:2.0.4-1\n\n")
	if len(pkgs) != 3 || pkgs[1].Name != "lone-debug" || pkgs[2].Version != "1:2.0.4-1" || pkgs[0].Meta == nil {
		t.Fatalf("ParseForeign = %+v", pkgs)
	}
}
