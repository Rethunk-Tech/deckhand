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
	if r := judge(d, nil); len(r.Flags) != 0 || r.Outdated || r.Target != d[:12] {
		t.Errorf("built at its branch tip is current: %+v", r)
	}
	git(t, dir, "checkout", "feat")
	d2 := commit(t, dir, "feat2.go", "package main\n")
	git(t, dir, "checkout", "main")
	if r := judge(d, nil); len(r.Flags) != 1 || r.Flags[0] != "branch-build" || r.Target != d2[:12] || !strings.Contains(r.Note, "feat") {
		t.Errorf("behind its branch tip: %+v", r)
	}
	head := commit(t, dir, "main.go", "package main // changed\n")
	if r := judge(a, nil); !r.Outdated {
		t.Error("a build input changed: outdated")
	}
	if r := judge(b, nil); !r.Outdated {
		t.Error("an older install of a changed build is outdated")
	}
	if r := judge(a, map[string]string{"modified": "true"}); !r.Outdated {
		t.Error("a dirty build of an older commit is outdated even when no build input changed since")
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
	if _, err := clone.Recipe(dir, dir, "", ""); err == nil {
		t.Error("no recipe must be an error")
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\ttrue\ninstall:\n\ttrue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := clone.Recipe(dir, "/canon/clone", "", ""); strings.Join(got, " ") != "make install SRC_HOME=/canon/clone" {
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

// buildClone makes a one-binary Go repo whose `make install` builds x into $(GOBIN), plus an
// installed copy of its first commit, and returns the clone, the installed path and the package.
func buildClone(t *testing.T) (dir string, p manager.Pkg) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir = t.TempDir()
	git(t, dir, "init", "-b", "main")
	commit(t, dir, "go.mod", "module example.invalid/x\n\ngo 1.22\n")
	commit(t, dir, "Makefile", "install:\n\ttest -z \"$(PREFIX)\" && go build -tags=$(TAGS) -o $(GOBIN)/x .\n")
	commit(t, dir, "main.go", "package main\n\nfunc main() {}\n")
	dest := filepath.Join(t.TempDir(), "x")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=true", "-o", dest, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seed build: %v\n%s", err, out)
	}
	return dir, manager.Pkg{Name: "x", Bins: []string{"x"}, Paths: map[string]string{"x": dest}, Meta: map[string]string{"dir": dir, "main": "example.invalid/x"}}
}

func TestUpdateBuildsStagedAndReplacesTheClaimedPath(t *testing.T) {
	dir, p := buildClone(t)
	dest := p.Paths["x"]
	before, _ := os.ReadFile(dest)
	commit(t, dir, "main.go", "package main\n\nfunc main() { println(1) }\n")
	if out, err := clone.New().Update(t.Context(), p, ""); err != nil {
		t.Fatalf("Update: %v\n%s", err, out)
	}
	after, _ := os.ReadFile(dest)
	if string(before) == string(after) {
		t.Error("the claimed binary did not change")
	}
	home, _ := os.UserHomeDir()
	if left, _ := os.ReadDir(filepath.Join(home, ".cache", "deckhand", "build")); len(left) != 0 {
		t.Errorf("scratch left behind: %v", left)
	}
	if wts := git(t, dir, "worktree", "list"); strings.Count(wts, "\n") != 0 {
		t.Errorf("worktree left registered:\n%s", wts)
	}
}

func TestUpdateRefusesADegradedBuild(t *testing.T) {
	dir, p := buildClone(t)
	dest := p.Paths["x"]
	before, _ := os.ReadFile(dest)
	// A recipe that exits 0 but builds with a tag the installed binary lacks.
	commit(t, dir, "Makefile", "install:\n\tgo build -tags=degraded -o $(GOBIN)/x .\n")
	out, err := clone.New().Update(t.Context(), p, "")
	if err == nil || !strings.Contains(err.Error(), "build tags changed") {
		t.Fatalf("Update = %v\n%s", err, out)
	}
	if after, _ := os.ReadFile(dest); string(before) != string(after) {
		t.Error("a degraded build replaced the good binary")
	}
}

func TestCleanupRemovesADiedRunsScratchAndWorktree(t *testing.T) {
	dir, _ := buildClone(t)
	home, _ := os.UserHomeDir()
	scratch := filepath.Join(home, ".cache", "deckhand", "build", "x-1")
	if err := os.MkdirAll(scratch, 0o750); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "worktree", "add", "--detach", filepath.Join(scratch, "src"), "main")
	if err := clone.New().Cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(scratch); err == nil {
		t.Error("scratch survived")
	}
	if wts := git(t, dir, "worktree", "list"); strings.Count(wts, "\n") != 0 {
		t.Errorf("worktree still registered:\n%s", wts)
	}
}

func TestUVReceiptMapsToCloneWithAndWithoutRev(t *testing.T) {
	for _, suffix := range []string{"", "?rev=main", "?subdirectory=py%2Fcli&rev=main"} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		cdir := filepath.Join(home, "src", "tool")
		tool := filepath.Join(home, ".local", "share", "uv", "tools", "tool")
		dist := filepath.Join(tool, "lib", "python3.13", "site-packages", "tool-1.dist-info")
		if err := os.MkdirAll(dist, 0o750); err != nil {
			t.Fatal(err)
		}
		rec := "[tool]\nrequirements = [{ name = \"tool\", git = \"file://" + cdir + suffix + "\" }, { name = \"w\", extras = [\"e\"], git = \"https://x.test/w?tag=v1\" }]\n"
		if err := os.WriteFile(filepath.Join(tool, "uv-receipt.toml"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
		du := `{"vcs_info":{"commit_id":"abcdef1234567"}}`
		if err := os.WriteFile(filepath.Join(dist, "direct_url.json"), []byte(du), 0o600); err != nil {
			t.Fatal(err)
		}
		pkgs := clone.New().UVTools()
		if len(pkgs) != 1 || pkgs[0].Meta["dir"] != cdir || pkgs[0].Meta["with"] != "w[e] @ git+https://x.test/w@v1" {
			t.Fatalf("suffix %q: got %+v, want dir %s", suffix, pkgs, cdir)
		}
		args := clone.UVInstallArgs(pkgs[0], cdir, "main")
		if got := strings.HasSuffix(args[len(args)-1], "@main#subdirectory=py/cli"); got != strings.Contains(suffix, "subdirectory") {
			t.Errorf("suffix %q: reinstalls %s", suffix, args[len(args)-1])
		}
	}
}

func TestUpdateNonGoUsesCloneHomeAndTheBuiltBranchsConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	// The recipe prints its baked home and PREFIX; the binary reports the commit it was built at.
	commit(t, dir, "Makefile", "install:\n\tmkdir -p $(PREFIX)/bin\n"+
		"\tprintf '#!/bin/sh\\necho \"x home=$(SRC_HOME) v $$(git -C $(SRC_HOME) rev-parse --short HEAD)\"\\n' > $(PREFIX)/bin/x\n"+
		"\tchmod +x $(PREFIX)/bin/x\n")
	commit(t, dir, ".deckhand.toml", "version = [\"-v\"]\n")
	dest := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(dest, []byte("#!/bin/sh\necho old\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := manager.Pkg{Name: "x", Bins: []string{"x"}, Paths: map[string]string{"x": dest}, Meta: map[string]string{"dir": dir}}
	// An uncommitted working-tree config must not be read.
	if err := os.WriteFile(filepath.Join(dir, ".deckhand.toml"), []byte("recipe = [\"false\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := clone.New().Update(t.Context(), p, ""); err != nil {
		t.Fatalf("Update: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(dest); !strings.Contains(string(got), "home="+dir+" ") {
		t.Errorf("the clone path was not baked in: %s", got)
	}
}

func TestUpdateRefusesANonGoBuildThatReportsAnotherCommit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	commit(t, dir, "Makefile", "install:\n\tmkdir -p $(PREFIX)/bin\n"+
		"\tprintf '#!/bin/sh\\necho x deadbee\\n' > $(PREFIX)/bin/x\n\tchmod +x $(PREFIX)/bin/x\n")
	dest := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(dest, []byte("#!/bin/sh\necho old\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := manager.Pkg{Name: "x", Bins: []string{"x"}, Paths: map[string]string{"x": dest}, Meta: map[string]string{"dir": dir}}
	if _, err := clone.New().Update(t.Context(), p, ""); err == nil || !strings.Contains(err.Error(), "not commit") {
		t.Fatalf("Update = %v", err)
	}
	if b, _ := os.ReadFile(dest); !strings.Contains(string(b), "old") {
		t.Error("a stale-commit build replaced the binary")
	}
}

func TestUVInstallArgsKeepTheReceiptsPythonAndExtras(t *testing.T) {
	t.Parallel()
	p := manager.Pkg{Name: "t", Meta: map[string]string{"python": "3.12", "extras": "a,b", "with": "w1>=1\nw2"}}
	got := strings.Join(clone.UVInstallArgs(p, "/c", "main"), " ")
	want := "tool install --force --python 3.12 --with w1>=1 --with w2 t[a,b] @ git+file:///c@main"
	if got != want {
		t.Errorf("args = %q, want %q", got, want)
	}
}

func TestServiceMatchesTheWholeProgramPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "") // a GitHub runner sets it, and it wins over HOME
	units := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(units, 0o750); err != nil {
		t.Fatal(err)
	}
	unit := "[Service]\nExecStart=-%h/bin/rgit serve\n"
	if err := os.WriteFile(filepath.Join(units, "rgit.service"), []byte(unit), 0o600); err != nil {
		t.Fatal(err)
	}
	wrapped := "[Service]\nExecStart=/usr/bin/env X=1 %h/bin/a\nExecStart=/bin/sh -c 'exec %h/bin/b --x'\n"
	if err := os.WriteFile(filepath.Join(units, "w.service"), []byte(wrapped), 0o600); err != nil {
		t.Fatal(err)
	}
	for bin, want := range map[string]bool{"rgit": true, "rg": false, "a": true, "b": true} {
		p := manager.Pkg{Paths: map[string]string{bin: filepath.Join(home, "bin", bin)}}
		if got := clone.New().Service(t.TempDir(), p); (got != "") != want {
			t.Errorf("service(%s) = %q", bin, got)
		}
	}
}

func TestGroupByCloneNamesOneRowPerClone(t *testing.T) {
	t.Parallel()
	mk := func(bin, rev string) manager.Pkg {
		meta := map[string]string{"dir": "/src/mortar-discord", "rev": rev, "main": "./cmd/" + bin}
		return manager.Pkg{Name: bin, Bins: []string{bin}, Paths: map[string]string{bin: "/b/" + bin}, Meta: meta}
	}
	got := clone.GroupByClone([]manager.Pkg{mk("a", "r1"), mk("a-bot", "r1"), mk("other", "r2")})
	if len(got) != 2 || got[0].Name != "mortar-discord" || len(got[0].Bins) != 2 || got[0].Meta["main:a-bot"] != "./cmd/a-bot" {
		t.Errorf("grouped = %+v", got)
	}
	if got[1].Name != "other" {
		t.Errorf("a lone binary keeps its name: %+v", got[1])
	}
}
