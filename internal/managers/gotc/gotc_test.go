package gotc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.27.5", "1.27.4", true},
		{"1.27.4", "1.27.5", false},
		{"1.27", "1.27.0", false},
		{"1.27.1", "1.27", true},
		{"1.28", "1.27.9", true},
		{"1.10", "1.9", true},
		{"1.27.5", "1.27.5", false},
		{"", "1.0", false},
		{"1.28rc1", "1.27.5", true},
		{"1.27.5", "1.28rc1", false},
		{"1.28.0", "1.28rc1", true},
		{"1.28rc1", "1.28.0", false},
		{"1.27.5 X:exp", "1.27.5", false},
		{"1.27.5", "devel go1.29-abcdef", false},
		{"1.27.5", "1.27.5 X:exp", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestPinRE(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]bool{"go1.27.5+auto": true, "go1.27": true, "auto": false, "local": false, "path": false} {
		if pinRE.MatchString(in) != want {
			t.Errorf("pinRE(%q) = %v, want %v", in, !want, want)
		}
	}
}

func TestInstalledStripsGoPrefix(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho go1.27.5\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	pkgs, err := New().Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Name != "go" || pkgs[0].Version != "1.27.5" {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
}
