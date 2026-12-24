package dnf_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
	if pkgs[1].Meta["degraded"] == "" || pkgs[1].Meta["failed"] != "1" {
		t.Errorf("meta = %+v", pkgs[1].Meta)
	}
}

func TestInstalledFailsOnlyWhenEveryEnabledRepoFailed(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for repos, wantErr := range map[string]bool{`[{"id":"a"}]`: true, `[{"id":"a"},{"id":"cached"}]`: false} {
		script := "#!/bin/sh\nif [ \"$1\" = repo ]; then echo '" + repos + "'; exit; fi\n" +
			"echo ' A   100% | 1 KiB/s |'\necho '>>> x verification error: k'\n"
		if err := os.WriteFile(filepath.Join(bin, "dnf"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := dnf.New().Installed(t.Context()); (err != nil) != wantErr {
			t.Errorf("repos %s: %v", repos, err)
		}
	}
}

func TestSeedKeysCopiesMissingNeverOverwrites(t *testing.T) {
	t.Parallel()
	root, user := t.TempDir(), t.TempDir()
	for _, n := range []string{"A.pub", "B.pub"} {
		rd := filepath.Join(root, "ts-1", "pubring")
		_ = os.MkdirAll(rd, 0o755)
		_ = os.WriteFile(filepath.Join(rd, n), []byte("root"), 0o600)
	}
	ud := filepath.Join(user, "ts-1", "pubring")
	_ = os.MkdirAll(ud, 0o755)
	_ = os.WriteFile(filepath.Join(ud, "A.pub"), []byte("mine"), 0o644)
	dnf.SeedKeys(root, user)
	a, _ := os.ReadFile(filepath.Join(ud, "A.pub"))
	b, _ := os.ReadFile(filepath.Join(ud, "B.pub"))
	if string(a) != "mine" || string(b) != "root" {
		t.Fatalf("A=%q B=%q", a, b)
	}
	if fi, _ := os.Stat(filepath.Join(ud, "B.pub")); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
}

func TestInstalledBoundsCheckUpdate(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "dnf"), []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	defer dnf.SetCheckUpdateTimeout(50 * time.Millisecond)()
	start := time.Now()
	if _, err := dnf.New().Installed(t.Context()); err == nil {
		t.Fatal("hung check-update must fail")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("deadline did not bound check-update")
	}
}
