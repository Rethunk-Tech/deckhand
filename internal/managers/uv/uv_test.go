package uv_test

import (
	"os/exec"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

func TestPEP440Order(t *testing.T) {
	t.Parallel()
	m := uv.New()
	order := []string{"1.0.dev1", "1.0a1", "1.0b2", "1.0rc1", "1.0", "1.0.post1", "1.1"}
	for i := 1; i < len(order); i++ {
		if c, ok := m.Compare(order[i-1], order[i]); !ok || c >= 0 {
			t.Errorf("%s should sort before %s (%d, %v)", order[i-1], order[i], c, ok)
		}
	}
	if c, _ := m.Compare("1.0", "1.0.0"); c != 0 {
		t.Error("trailing zeros are equal")
	}
	if _, ok := m.Compare("1.0", "nonsense"); ok {
		t.Error("garbage is unorderable")
	}
	for cur, want := range map[string]string{"0.17.8": "0.18.dev0", "2.3.1": "3.dev0"} {
		if got, _ := m.Ceiling(cur); got != want {
			t.Errorf("Ceiling(%s) = %q, want %q", cur, got, want)
		}
	}
}

func TestInstalledAndLatestAgainstRealUV(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("no uv")
	}
	m := uv.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Name == "" || p.Version == "" || len(p.Bins) == 0 {
			t.Errorf("incomplete row %+v", p)
		}
	}
	if testing.Short() || len(pkgs) == 0 {
		return
	}
	for _, p := range pkgs {
		if len(p.Flags) > 0 {
			continue // A git-sourced tool has no PyPI page.
		}
		rel, err := m.Latest(t.Context(), p, "")
		if err != nil || rel.Overall == "" {
			t.Errorf("Latest(%s) = %+v, %v", p.Name, rel, err)
		}
		return
	}
}
