package brew_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/brew"
)

func TestBuildKeepsOnRequestAndOutdatedDependencies(t *testing.T) {
	t.Parallel()
	info := `{"formulae":[
	 {"name":"act","tap":"homebrew/core","installed":[{"version":"0.2.99","installed_on_request":true}]},
	 {"name":"python@3.15","tap":"homebrew/core","installed":[{"version":"3.15.3","installed_on_request":false}]},
	 {"name":"abseil","tap":"homebrew/core","installed":[{"version":"1","installed_on_request":false}]}]}`
	out := `{"formulae":[{"name":"python@3.15","current_version":"3.15.4"}],"casks":[]}`
	pkgs, err := brew.New().Build([]byte(info), []byte(out))
	if err != nil || len(pkgs) != 2 || pkgs[1].Meta["current"] != "3.15.4" {
		t.Fatalf("Build = %+v, %v", pkgs, err)
	}
	if v := brew.TapVersion("class X\n  version \"3.8.0-beta.11\"\n  url \"x/v9/\"\n"); v != "3.8.0-beta.11" {
		t.Errorf("TapVersion = %q", v)
	}
	rev := "class X\n  version \"1.0.0\"\n  revision 1\n  bottle do\n    revision 9\n  end\n  resource \"x\" do\n    version \"9.9.9\"\n    revision 3\n  end\n"
	if v := brew.TapVersion(rev); v != "1.0.0_1" {
		t.Errorf("TapVersion revision = %q", v)
	}
}

// fakeBrew puts a `brew` on PATH that only keeps a pin list in a scratch file, so the pin flow
// runs without touching the host's formulae.
func fakeBrew(t *testing.T, pinned string) string {
	t.Helper()
	dir := t.TempDir()
	pins := filepath.Join(dir, "pins")
	if err := os.WriteFile(pins, []byte(pinned), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
list) cat "$PINS" ;;
pin) shift; for n in "$@"; do echo "$n" >> "$PINS"; done ;;
unpin) shift; for n in "$@"; do grep -vx "$n" "$PINS" > "$PINS.new"; mv "$PINS.new" "$PINS"; done ;;
*) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "brew"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PINS", pins)
	t.Setenv("HOME", dir)
	return pins
}

func readPins(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(b))
	slices.Sort(lines)
	return strings.Join(lines, ",")
}

func TestPinAndRestoreKeepThePriorSetExactly(t *testing.T) {
	pins := fakeBrew(t, "mine\n")
	m := brew.New()
	if err := m.Pin(t.Context(), []string{"held", "mine"}); err != nil {
		t.Fatal(err)
	}
	if got := readPins(t, pins); got != "held,mine" {
		t.Fatalf("pinned during the run = %s", got)
	}
	// A died run: a fresh manager sees the record, the report flags it, and Restore undoes it.
	pkgs, err := brew.New().Build([]byte(`{"formulae":[{"name":"held","tap":"homebrew/core","pinned":true,"installed":[{"version":"1","installed_on_request":true}]}]}`), []byte(`{"formulae":[]}`))
	if err != nil || !slices.Contains(pkgs[0].Flags, "stale-pins") {
		t.Fatalf("stale pin flag: %+v %v", pkgs, err)
	}
	if err := brew.New().Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := readPins(t, pins); got != "mine" {
		t.Errorf("restored pins = %s", got)
	}
	if err := brew.New().Restore(t.Context()); err != nil {
		t.Errorf("restore with no record is a no-op: %v", err)
	}
}

func TestRestoreLeavesPinsWhenRecordIsDamaged(t *testing.T) {
	pins := fakeBrew(t, "mine\n")
	state := filepath.Join(os.Getenv("HOME"), ".local", "state", "deckhand", "brew-pins.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := brew.New().Restore(t.Context()); err == nil {
		t.Fatal("a damaged record must error")
	}
	if got := readPins(t, pins); got != "mine" {
		t.Errorf("pins after damaged restore = %s", got)
	}
}

func TestUpgradeSkipsInstallCleanup(t *testing.T) {
	fakeBrew(t, "")
	script := "#!/bin/sh\necho \"cleanup=$HOMEBREW_NO_INSTALL_CLEANUP\"\n"
	brewPath, err := exec.LookPath("brew")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brewPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := brew.New().Update(t.Context(), manager.Pkg{Name: "x"}, "")
	if err != nil || !strings.Contains(out, "cleanup=1") {
		t.Errorf("Update = %q, %v", out, err)
	}
}

func TestLatestFlagsAMajorCrossing(t *testing.T) {
	t.Parallel()
	p := manager.Pkg{Name: "x", Version: "1.4.0", Meta: map[string]string{"tap": "homebrew/core", "current": "2.0.0"}}
	rel, err := brew.New().Latest(t.Context(), p, "")
	if err != nil || !rel.Outdated || !rel.Major {
		t.Errorf("1.4.0 -> 2.0.0 is major: %+v %v", rel, err)
	}
	p.Meta["current"] = "1.5.0"
	if rel, _ := brew.New().Latest(t.Context(), p, ""); rel.Major {
		t.Error("1.4.0 -> 1.5.0 is not major")
	}
}

func TestLatestOrdersRevisionSuffixes(t *testing.T) {
	t.Parallel()
	p := manager.Pkg{Name: "llvm", Version: "21.1.0_1", Meta: map[string]string{"tap": "homebrew/core", "current": "22.1.0", "hold_max": "21.1.0_2"}}
	rel, err := brew.New().Latest(t.Context(), p, "")
	if err != nil || rel.Outdated || len(rel.Flags) != 1 || rel.Flags[0] != "held" {
		t.Errorf("22.1.0 is past the hold: %+v %v", rel, err)
	}
	p.Meta["hold_max"] = ""
	if rel, _ := brew.New().Latest(t.Context(), p, ""); !rel.Major {
		t.Error("21.1.0_1 -> 22.1.0 is major")
	}
	p.Meta["current"] = "21.1.0_2"
	if rel, _ := brew.New().Latest(t.Context(), p, ""); !rel.Outdated || rel.Major {
		t.Errorf("a revision bump is a minor update: %+v", rel)
	}
}

func TestBuildReadsTheNewestKeg(t *testing.T) {
	t.Parallel()
	info := `{"formulae":[{"name":"x","tap":"homebrew/core","installed":[{"version":"1.7","installed_on_request":true},{"version":"1.8","installed_on_request":true}]}]}`
	pkgs, err := brew.New().Build([]byte(info), []byte(`{"formulae":[]}`))
	if err != nil || len(pkgs) != 1 || pkgs[0].Version != "1.8" {
		t.Fatalf("Build = %+v, %v", pkgs, err)
	}
}
