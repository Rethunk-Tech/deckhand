package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDropInBeatsToolsTomlAndTwoDropInsClash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "tools.toml"), "[tool.a]\nversion = [\"a\", \"--version\"]\n")
	write(t, filepath.Join(dir, "tools.d", "bosun.toml"), `[tool.a]
version = ["a2", "-V"]
update = ["a2", "update"]
self_update = { file = "~/.a.json", key = "auto" }
`)
	got, err := tools.Load(dir)
	if err != nil || got["a"].Version[0] != "a2" || got["a"].SelfUpdate.Key != "auto" {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	write(t, filepath.Join(dir, "tools.d", "other.toml"), "[tool.a]\nversion = [\"x\"]\n")
	if _, err := tools.Load(dir); err == nil {
		t.Error("a tool in two drop-ins must fail: each tool has one home")
	}
}

func TestEntryWithoutVersionFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "tools.toml"), "[tool.a]\nupdate = [\"a\"]\n")
	if _, err := tools.Load(dir); err == nil {
		t.Error("version is required")
	}
}

func TestHostToolsTomlLoads(t *testing.T) {
	t.Parallel()
	dir, err := tools.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tools.toml")); err != nil {
		t.Skip("no host tools.toml")
	}
	if _, err := tools.Load(dir); err != nil {
		t.Error(err)
	}
}

func TestLoadAppImages(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "tools.toml"), "[appimage.Mortar]\nreleases = \"o/mortar\"\n")
	write(t, filepath.Join(dir, "tools.d", "x.toml"), "[appimage.Mortar]\nreleases = \"o/other\"\n")
	got, err := tools.LoadAppImages(dir)
	if err != nil || got["Mortar"].Releases != "o/other" {
		t.Fatalf("LoadAppImages = %+v, %v", got, err)
	}
	write(t, filepath.Join(dir, "tools.d", "x.toml"), "[appimage.Mortar]\n")
	if _, err := tools.LoadAppImages(dir); err == nil {
		t.Error("an entry without releases must fail")
	}
}

func TestLoadInstallsWantsOneManager(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "tools.d", "x.toml"), "[install.a]\ngo = \"m/a\"\n")
	got, err := tools.LoadInstalls(dir)
	if err != nil || got["a"].Go != "m/a" {
		t.Fatalf("LoadInstalls = %+v, %v", got, err)
	}
	write(t, filepath.Join(dir, "tools.d", "x.toml"), "[install.a]\ngo = \"m/a\"\nuv = \"a\"\n")
	if _, err := tools.LoadInstalls(dir); err == nil {
		t.Error("two managers must fail")
	}
	write(t, filepath.Join(dir, "tools.d", "x.toml"), "[install.a]\nrelease = { repo = \"o/a\", version = \"1\", asset = \"a\" }\n")
	if _, err := tools.LoadInstalls(dir); err == nil {
		t.Error("a release without sha256 must fail")
	}
}

func FuzzLoad(f *testing.F) {
	for _, seed := range []string{
		"[tool.a]\nversion = [\"a\", \"--version\"]\nbins = [\"a\"]\n",
		"[tool.a]\nversion = [\"a\"]\n[tool.a.self_update]\nfile = \"f\"\nkey = \"k\"\n",
		"[appimage.x]\nreleases = \"o/r\"\n",
		"", "[tool", "[tool.a]\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "tools.toml"), doc)
		_, _ = tools.Load(dir)
		_, _ = tools.LoadAppImages(dir)
		_, _ = tools.LoadInstalls(dir)
	})
}

func TestSetsLoadAndTerminalToolsStayInTheirOwnSet(t *testing.T) {
	t.Parallel()
	all, sets, err := tools.Known()
	if err != nil || all["git"].DNF != "git" || len(sets["bosun"]) == 0 || len(sets["sessions"]) == 0 || len(sets["terminal"]) == 0 {
		t.Fatalf("%v %v", sets, err)
	}
	for set, names := range sets {
		for _, n := range names {
			if n == "rtk" || set != "terminal" && n != "brew" && slices.Contains(sets["terminal"], n) {
				t.Errorf("set %s holds %s", set, n)
			}
		}
	}
}

// Debian's fd-find installs fdfind, and the sessions set is for shells that load no alias.
func TestSessionsSetNamesItsCommandsOnDebian(t *testing.T) {
	t.Parallel()
	all, _, err := tools.Known()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all["fd"].Sources {
		if s.APT != "" {
			t.Errorf("fd offers apt's %s, which gives no fd command", s.APT)
		}
	}
}

// A second source would let the plan list a distribution's older package before Homebrew is there,
// so these come from Homebrew alone, and a set that holds one installs Homebrew too.
func TestDeveloperToolsComeFromHomebrew(t *testing.T) {
	t.Parallel()
	all, sets, err := tools.Known()
	if err != nil {
		t.Fatal(err)
	}
	brew := func(n string) bool {
		e := all[n]
		return e.Brew != "" || len(e.Sources) == 1 && e.Sources[0].Brew != ""
	}
	for _, n := range []string{
		"node", "shellcheck", "yq", "gitleaks", "tokei", "jq", "gh", "rg",
		"fzf", "zoxide", "eza", "bat", "delta", "atuin", "skopeo", "kubectl", "doctl", "pandoc", "weasyprint",
	} {
		if !brew(n) {
			t.Errorf("%s does not come from Homebrew alone", n)
		}
	}
	for set, names := range sets {
		if slices.ContainsFunc(names, brew) && !slices.Contains(names, "brew") {
			t.Errorf("set %s needs Homebrew and does not install it", set)
		}
	}
}
