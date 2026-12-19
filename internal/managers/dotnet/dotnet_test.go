package dotnet_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/dotnet"
)

func TestFourPartVersionsOrderNumerically(t *testing.T) {
	t.Parallel()
	m := dotnet.New()
	if c, ok := m.Compare("11.1.0.9782", "11.3.0.10298"); !ok || c >= 0 {
		t.Errorf("Compare = %d, %v", c, ok)
	}
	if got, _ := m.Ceiling("11.1.0.9782"); got != "11.999999.999999.999999" {
		t.Errorf("Ceiling = %s", got)
	}
	pkgs := m.Parse("Package Id      Version          Commands\n-----------------------------------------\ndocfx           2.78.5           docfx   \n")
	if len(pkgs) != 1 || pkgs[0].Name != "docfx" || pkgs[0].Bins[0] != "docfx" {
		t.Errorf("Parse = %+v", pkgs)
	}
}
