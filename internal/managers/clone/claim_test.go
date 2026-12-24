package clone_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/managers/clone"
)

// fleet points the clone lookup and HOME at a temporary tree and returns its clone root and PATH dir.
func fleet(t *testing.T) (root, bin string) {
	t.Helper()
	home := t.TempDir()
	root, bin = filepath.Join(home, "src"), filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	oldRoot, oldProjects := gitclone.GithubRoot, gitclone.ProjectsDir
	gitclone.GithubRoot, gitclone.ProjectsDir = root, filepath.Join(home, "Projects")
	t.Cleanup(func() { gitclone.GithubRoot, gitclone.ProjectsDir = oldRoot, oldProjects })
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return root, bin
}

func newClone(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-b", "main")
	return commit(t, dir, "main.c", body)
}

// elfPrinting builds a non-Go ELF at path that prints line.
func elfPrinting(t *testing.T, path, line string) {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	src := filepath.Join(t.TempDir(), "m.c")
	if err := os.WriteFile(src, []byte("#include <stdio.h>\nint main(void){puts(\""+line+"\");return 0;}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), cc, "-o", path, src).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
}

func TestInstalledPicksTheCloneHoldingTheCommit(t *testing.T) {
	root, bin := fleet(t)
	newClone(t, filepath.Join(root, "aaa", "mytool"), "one")
	want := filepath.Join(root, "zzz", "mytool")
	elfPrinting(t, filepath.Join(bin, "mytool"), "mytool "+newClone(t, want, "two"))
	pkgs, err := clone.New().Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Meta["dir"] != want {
		t.Fatalf("Installed = %+v, %v; want the clone %s", pkgs, err, want)
	}
	elfPrinting(t, filepath.Join(bin, "mytool"), "mytool deadbeefdeadbeef")
	if pkgs, _ := clone.New().Installed(t.Context()); len(pkgs) != 0 {
		t.Errorf("claimed %+v though neither clone holds the commit", pkgs)
	}
}

func TestInstalledNeverRunsAScript(t *testing.T) {
	root, bin := fleet(t)
	elfPrinting(t, filepath.Join(bin, "real"), "real "+newClone(t, filepath.Join(root, "o", "real"), "r"))
	rev := newClone(t, filepath.Join(root, "o", "script"), "s")
	ran := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "script"), []byte("#!/bin/sh\n: > "+ran+"\necho script "+rev+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	pkgs, err := clone.New().Installed(t.Context())
	if err != nil || len(pkgs) != 1 || pkgs[0].Name != "real" {
		t.Errorf("Installed = %+v, %v; want only the ELF", pkgs, err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a script was run")
	}
}
