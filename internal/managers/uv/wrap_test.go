package uv_test

import (
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

func TestParseJoinsWrappedRequiredAndDropsOrphanBins(t *testing.T) {
	out := "pkg v1.0 [required:  git+https://example.test/r.git#subdirectory=pkg\n]\n- bin\norphan header\n- stolen\nok v2.0\n- ok\n"
	pkgs := uv.New().Parse(out)
	if len(pkgs) != 2 || pkgs[0].Name != "pkg" || len(pkgs[0].Bins) != 1 || pkgs[0].Bins[0] != "bin" {
		t.Fatalf("wrapped pkg = %+v", pkgs)
	}
	if !strings.Contains(pkgs[0].Meta["spec"], "subdirectory=pkg") {
		t.Errorf("spec = %q", pkgs[0].Meta["spec"])
	}
	if pkgs[1].Name != "ok" || len(pkgs[1].Bins) != 1 {
		t.Fatalf("ok = %+v", pkgs[1])
	}
}
