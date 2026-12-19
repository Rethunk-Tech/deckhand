package gitclone_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
)

func TestForDeclaredModuleFindsASubdirModuleHoldingTheRevision(t *testing.T) {
	root := t.TempDir()
	old := gitclone.GithubRoot
	gitclone.GithubRoot = root
	t.Cleanup(func() { gitclone.GithubRoot = old })
	dir := filepath.Join(root, "Fork", "wails")
	if err := os.MkdirAll(filepath.Join(dir, "v3"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "v3", "go.mod"), []byte("module github.com/wailsapp/wails/v3\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-qm", "x")
	rev := run("rev-parse", "HEAD")
	if got, ok := gitclone.ForDeclaredModule(t.Context(), "github.com/wailsapp/wails/v3", rev); !ok || got != dir {
		t.Errorf("found = %q, %v", got, ok)
	}
	if _, ok := gitclone.ForDeclaredModule(t.Context(), "github.com/wailsapp/wails/v3", strings.Repeat("0", 40)); ok {
		t.Error("claimed a clone lacking the revision")
	}
	if _, ok := gitclone.ForDeclaredModule(t.Context(), "github.com/other/m", rev); ok {
		t.Error("claimed a clone declaring another module")
	}
}
