package clone_test

import (
	"debug/buildinfo"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/clone"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, file, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", file)
	git(t, dir, "commit", "-m", "c "+file+body)
	return git(t, dir, "rev-parse", "HEAD")
}

func TestLatestJudgesByAncestryAndBuildInputs(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	commit(t, dir, "go.mod", "module x\n")
	a := commit(t, dir, "main.go", "package main\n")
	b := commit(t, dir, "README.md", "docs\n") // Not a build input.
	git(t, dir, "branch", "feat")
	git(t, dir, "checkout", "feat")
	d := commit(t, dir, "feat.go", "package main\n")
	git(t, dir, "checkout", "main")

	m := clone.New()
	judge := func(rev string, extra map[string]string) manager.Release {
		t.Helper()
		meta := map[string]string{"dir": dir, "rev": rev}
		maps.Copy(meta, extra)
		rel, err := m.Latest(t.Context(), manager.Pkg{Name: "x", Meta: meta}, "")
		if err != nil {
			t.Fatal(err)
		}
		return rel
	}
	if r := judge(a, nil); r.Outdated {
		t.Error("only a doc file changed since the install: current")
	}
	if r := judge(b, nil); r.Outdated || len(r.Flags) != 0 {
		t.Errorf("install at HEAD is current: %+v", r)
	}
	if r := judge(b, map[string]string{"modified": "true"}); len(r.Flags) != 1 || r.Flags[0] != "ahead" {
		t.Errorf("a dirty build at HEAD is ahead: %+v", r)
	}
	if r := judge(strings.Repeat("0", 40), nil); !r.Outdated {
		t.Error("a commit unknown to the clone is outdated")
	}
	if r := judge(d, nil); len(r.Flags) != 1 || r.Flags[0] != "branch-build" {
		t.Errorf("still a deliberate build: %+v", r)
	}
	head := commit(t, dir, "main.go", "package main // changed\n")
	if r := judge(a, nil); !r.Outdated {
		t.Error("a build input changed: outdated")
	}
	if r := judge(b, nil); !r.Outdated {
		t.Error("an older install of a changed build is outdated")
	}
	if r := judge(head, map[string]string{"modified": "true"}); len(r.Flags) != 1 || r.Flags[0] != "ahead" {
		t.Errorf("dirty build at HEAD: %+v", r)
	}
	git(t, dir, "branch", "-D", "feat")
	if r := judge(d, nil); !r.Outdated {
		t.Error("a diverged commit reachable from no branch is outdated")
	}
}

func TestIsBuildInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang, file string
		want       bool
	}{
		{"go", "README.md", false},
		{"go", "docs/x.go", false},
		{"go", "a_test.go", false},
		{"go", "texts/faq/a.md", true},
		{"rust", "rules.d/x.toml", true},
		{"node", "src/a.ts", true},
		{"node", "README.md", false},
		{"python", "pkg/a.py", true},
		{"python", "tests/a.py", false},
	} {
		if got := clone.IsBuildInput(c.lang, c.file); got != c.want {
			t.Errorf("IsBuildInput(%s, %s) = %v", c.lang, c.file, got)
		}
	}
}

func TestLastSHAAndRecipeAndSameBuild(t *testing.T) {
	t.Parallel()
	if got := clone.LastSHA("canon 76f500a (76f500a)"); got != "76f500a" {
		t.Errorf("LastSHA = %q", got)
	}
	if got := clone.LastSHA("heft 0.14.0~9ff9470"); got != "9ff9470" {
		t.Errorf("LastSHA = %q", got)
	}
	dir := t.TempDir()
	if _, err := clone.Recipe(dir, "", ""); err == nil {
		t.Error("no recipe must be an error")
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\ttrue\ninstall:\n\ttrue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := clone.Recipe(dir, "", ""); got[0] != "make" || got[1] != "install" {
		t.Errorf("Recipe = %v", got)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bi, err := buildinfo.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := clone.SameBuild(bi, bi); err != nil {
		t.Errorf("a build equals itself: %v", err)
	}
	other := *bi
	other.Settings = append([]debug.BuildSetting{{Key: "-tags", Value: "rgit_sql"}}, bi.Settings...)
	if err := clone.SameBuild(bi, &other); err == nil {
		t.Error("a dropped or added build tag must fail")
	}
}
