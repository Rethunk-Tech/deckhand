package apply_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
)

func row(mgr, tool, installed, target, major string, flags ...string) report.Row {
	return report.Row{Key: mgr + ":" + tool, Tool: tool, Manager: mgr, Installed: installed, Target: target, MajorTarget: major, Flags: flags}
}

func TestSelectTakesActionableMajorAndNamedRows(t *testing.T) {
	t.Parallel()
	later := row("self", "claude", "1", "2", "")
	later.Later = true
	rep := report.Report{
		Actionable: []report.Row{row("a", "x", "1", "1.1", "2.0"), later},
		Major:      []report.Row{row("a", "x", "1", "1.1", "2.0"), row("a", "y", "1", "", "3.0")},
		Info:       []report.Row{row("a", "n", "1", "", "", "nightly"), row("a", "h", "1", "", "", "held")},
	}
	p := apply.Select(rep, apply.Options{})
	if len(p.Todo) != 1 || p.Todo[0].Target != "1.1" || len(p.NeedMajor) != 1 || len(p.Refused) != 0 {
		t.Errorf("bare apply: %+v", p)
	}
	p = apply.Select(rep, apply.Options{Major: true})
	if len(p.Todo) != 2 || p.Todo[0].Target != "2.0" || p.Todo[1].Target != "3.0" {
		t.Errorf("--major: %+v", p.Todo)
	}
	p = apply.Select(rep, apply.Options{Named: true})
	if len(p.Todo) != 2 || len(p.Refused) != 3 || p.Refused[1].Reason != "major 3.0: needs --major" ||
		!strings.Contains(p.Refused[2].Reason, "[held]") {
		t.Errorf("named: todo %+v refused %+v", p.Todo, p.Refused)
	}
}

func TestCheckMove(t *testing.T) {
	t.Parallel()
	sv := semverMgr{}
	for _, c := range []struct {
		before, after, target string
		fail                  bool
	}{
		{"1.0.0", "1.1.0", "1.1.0", false},
		{"1.0.0", "1.0.0", "1.1.0", true},
		{"1.1.0", "1.0.0", "1.0.5", true},
		{"unknown", "1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.0", "", false},
		{"1.0.0", "1.0.0", "1.0.0", false},
		{"1.0.0", "", "", true},
		{"1.0.0", "unknown", "", true},
	} {
		if _, err := apply.CheckMove(sv, c.before, c.after, c.target); (err != nil) != c.fail {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// semverMgr satisfies manager.Manager only through the embedded nil interface; CheckMove asks it
// for nothing but the Orderer it does not implement.
type semverMgr struct{ manager.Manager }

type updatedMgr struct {
	manager.Manager
	pkgs []manager.Pkg
	err  error
}

func (m updatedMgr) Installed(context.Context) ([]manager.Pkg, error) { return m.pkgs, nil }
func (m updatedMgr) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", m.err
}

func TestRunVerifiesRenamedPackageByBin(t *testing.T) {
	t.Parallel()
	m := updatedMgr{pkgs: []manager.Pkg{{Name: "module/v2", Version: "2.0.0", Bins: []string{"tool"}}}}
	r := row("go", "module", "1.0.0", "2.0.0", "")
	r.Bins = []string{"tool"}
	var out bytes.Buffer
	if n := apply.Run(t.Context(), &out, map[string]manager.Manager{"go": m}, report.Report{}, apply.Plan{Todo: []apply.Item{{Row: r, Target: "2.0.0"}}}, apply.Options{}); n != 0 {
		t.Errorf("renamed package failed: %s", &out)
	}
}

func TestRunReportsUpdateErrorAndVanishedPackage(t *testing.T) {
	t.Parallel()
	for _, m := range []updatedMgr{{err: errors.New("update failed")}, {}} {
		var out bytes.Buffer
		r := row("x", "tool", "1.0.0", "2.0.0", "")
		if n := apply.Run(t.Context(), &out, map[string]manager.Manager{"x": m}, report.Report{}, apply.Plan{Todo: []apply.Item{{Row: r}}}, apply.Options{}); n != 1 {
			t.Errorf("failure not reported: %s", &out)
		}
	}
}

// pinMgr records its calls; Update moves the version unless failUpdate is set.
type pinMgr struct {
	id         string
	pinErr     error
	pinned     []string
	restored   int
	updated    []string
	version    string
	failUpdate bool
}

func (p *pinMgr) ID() string       { return p.id }
func (*pinMgr) Detect() bool       { return true }
func (*pinMgr) Prefixes() []string { return nil }
func (p *pinMgr) Installed(context.Context) ([]manager.Pkg, error) {
	return nil, nil
}

func (*pinMgr) Latest(context.Context, manager.Pkg, string) (manager.Release, error) {
	return manager.Release{}, nil
}

func (p *pinMgr) Update(_ context.Context, pk manager.Pkg, _ string) (string, error) {
	p.updated = append(p.updated, pk.Name)
	if p.failUpdate {
		return "", errors.New("boom")
	}
	return "", nil
}
func (p *pinMgr) Pin(_ context.Context, names []string) error { p.pinned = names; return p.pinErr }
func (p *pinMgr) Restore(context.Context) error               { p.restored++; return nil }

// The row vanishes from Installed (a dependency no longer outdated); InstalledVersion still finds it.
func (p *pinMgr) InstalledVersion(context.Context, string) (string, error) { return p.version, nil }

func TestRunPinsHoldsRestoresAndVerifiesVanishedDependencies(t *testing.T) {
	t.Parallel()
	m := &pinMgr{id: "brew", version: "2.0"}
	rep := report.Report{
		Held:      map[string][]string{"brew": {"held"}},
		MajorOnly: map[string][]string{"brew": {"llvm"}},
	}
	plan := apply.Plan{Todo: []apply.Item{{Row: row("brew", "dep", "1.0", "2.0", ""), Target: "2.0"}}}
	var w bytes.Buffer
	if failed := apply.Run(t.Context(), &w, map[string]manager.Manager{"brew": m}, rep, plan, apply.Options{}); failed != 0 {
		t.Fatalf("failed %d: %s", failed, w.String())
	}
	if strings.Join(m.pinned, ",") != "held,llvm" || m.restored != 1 {
		t.Errorf("pinned %v restored %d", m.pinned, m.restored)
	}
	m = &pinMgr{id: "brew", version: "2.0"}
	apply.Run(t.Context(), &w, map[string]manager.Manager{"brew": m}, rep, plan, apply.Options{Major: true})
	if strings.Join(m.pinned, ",") != "held" {
		t.Errorf("--major leaves major-only formulae unpinned: %v", m.pinned)
	}
}

func TestRunFailedPinSkipsUpdatesAndStillRestores(t *testing.T) {
	t.Parallel()
	m := &pinMgr{id: "brew", pinErr: errors.New("no pin"), version: "2.0"}
	plan := apply.Plan{Todo: []apply.Item{{Row: row("brew", "a", "1.0", "2.0", ""), Target: "2.0"}}}
	var w bytes.Buffer
	failed := apply.Run(t.Context(), &w, map[string]manager.Manager{"brew": m}, report.Report{}, plan, apply.Options{})
	if failed != 2 || len(m.updated) != 0 || m.restored != 1 {
		t.Errorf("failed %d updated %v restored %d: %s", failed, m.updated, m.restored, w.String())
	}
}

func TestRunStopsWhenInterrupted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m := &pinMgr{id: "x"}
	plan := apply.Plan{Todo: []apply.Item{{Row: row("x", "a", "1", "2", "")}}}
	var w bytes.Buffer
	if failed := apply.Run(ctx, &w, map[string]manager.Manager{"x": m}, report.Report{}, plan, apply.Options{}); failed != 1 || len(m.updated) != 0 {
		t.Errorf("failed %d updated %v", failed, m.updated)
	}
}

func TestPrepareRestoresPinners(t *testing.T) {
	t.Parallel()
	m := &pinMgr{id: "brew"}
	if err := apply.Prepare(t.Context(), []manager.Manager{m}); err != nil || m.restored != 1 {
		t.Errorf("err %v restored %d", err, m.restored)
	}
}

func TestLockRefusesASecondHolderAndFreesOnRelease(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "apply.lock")
	release, err := apply.Lock(path)
	if runtime.GOOS == "windows" {
		if err == nil {
			release()
			t.Fatal("apply must refuse to run without a Unix lock")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply.Lock(path); !errors.Is(err, apply.ErrLocked) {
		t.Errorf("second lock: %v", err)
	}
	release()
	release, err = apply.Lock(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	release()
}

type finisher struct {
	manager.Manager
	runs int
}

func (f *finisher) ID() string { return "brew" }

func (f *finisher) Finish(context.Context) (string, error) { f.runs++; return "", nil }

func (f *finisher) Refresh(context.Context) (string, error) { return "", errors.New("offline") }

func TestRefreshReportsAFailure(t *testing.T) {
	t.Parallel()
	var w strings.Builder
	if n := apply.Refresh(t.Context(), &w, []manager.Manager{&finisher{}}, apply.Options{}); n != 1 || w.String() != "FAIL brew refresh: offline\n" {
		t.Errorf("failed=%d out=%q", n, w.String())
	}
}

func TestFinishCleansOnlyAnUnnamedApply(t *testing.T) {
	t.Parallel()
	f := &finisher{}
	var w strings.Builder
	apply.Finish(t.Context(), &w, []manager.Manager{f}, report.Report{}, apply.Options{Named: true})
	apply.Finish(t.Context(), &w, []manager.Manager{f}, report.Report{}, apply.Options{})
	if f.runs != 1 || w.String() != "ok   brew cleanup\n" {
		t.Errorf("runs=%d out=%q", f.runs, w.String())
	}
}

func TestSelectLeavesLaterDuplicates(t *testing.T) {
	t.Parallel()
	rep := report.Report{Major: []report.Row{{Key: "x:a", MajorTarget: "2.0.0", Later: true}}}
	if p := apply.Select(rep, apply.Options{Major: true}); len(p.Todo) != 0 {
		t.Errorf("todo = %+v", p.Todo)
	}
	if p := apply.Select(rep, apply.Options{Major: true, Named: true}); len(p.Refused) != 1 {
		t.Errorf("refused = %+v", p.Refused)
	}
	rep = report.Report{Actionable: []report.Row{{Key: "x:a", Target: "1.1.0", Later: true}}}
	if rep.ExitCode() != 0 {
		t.Error("a later row alone is nothing to do")
	}
}

type pinFinisher struct {
	finisher
	log    []string
	pinErr error
}

func (p *pinFinisher) Pin(_ context.Context, n []string) error {
	p.log = append(p.log, "pin "+strings.Join(n, ","))
	return p.pinErr
}

func (p *pinFinisher) Restore(context.Context) error { p.log = append(p.log, "restore"); return nil }

func (p *pinFinisher) Finish(context.Context) (string, error) {
	p.log = append(p.log, "cleanup")
	return "", nil
}

func TestFinishPinsHeldAroundTheCleanup(t *testing.T) {
	t.Parallel()
	p := &pinFinisher{}
	var w strings.Builder
	apply.Finish(t.Context(), &w, []manager.Manager{p}, report.Report{Held: map[string][]string{"brew": {"dep"}}}, apply.Options{})
	if got := strings.Join(p.log, ";"); got != "pin dep;cleanup;restore" {
		t.Errorf("log = %s", got)
	}
	p = &pinFinisher{pinErr: errors.New("no pin")}
	apply.Finish(t.Context(), &w, []manager.Manager{p}, report.Report{Held: map[string][]string{"brew": {"dep"}}}, apply.Options{})
	if got := strings.Join(p.log, ";"); got != "pin dep;restore" {
		t.Errorf("failed pin log = %s", got)
	}
}

func TestTallyEndsOnTheFailures(t *testing.T) {
	t.Parallel()
	var w strings.Builder
	tl := &apply.Tally{W: &w}
	fmt.Fprintf(tl, "FAIL go:gopls: boom\n  log\n")
	fmt.Fprintf(tl, "ok   uv cleanup\n")
	fmt.Fprintf(tl, "ok   go:dlv 1.0 -> 1.1\n")
	fmt.Fprintf(tl, "skipped: running appimage:x\n")
	fmt.Fprintf(tl, "skipped: uv cleanup, in use\n")
	tl.Summary()
	if !strings.HasSuffix(w.String(), "updated 1, skipped 1\nfailed: go:gopls\n") {
		t.Errorf("out = %q", w.String())
	}
}

func TestPreviewRunsNothing(t *testing.T) {
	t.Parallel()
	f := &finisher{}
	var w strings.Builder
	apply.Preview(&w, []manager.Manager{f}, apply.Plan{Todo: []apply.Item{{Row: report.Row{Key: "brew:x", Installed: "1"}, Target: "2"}}}, apply.Options{})
	if f.runs != 0 || w.String() != "would run brew refresh\nwould update brew:x 1 -> 2\nwould run brew cleanup\n" {
		t.Errorf("runs=%d out=%q", f.runs, w.String())
	}
}

func TestUncheckedManagersFailAnUnnamedRun(t *testing.T) {
	t.Parallel()
	rep := report.Report{Managers: []report.ManagerStatus{{ID: "go"}, {ID: "uv", Error: "exit 1"}, {ID: "npm", LatestError: "timeout"}}}
	var out bytes.Buffer
	tally := &apply.Tally{W: &out}
	if n := apply.Unchecked(tally, rep, apply.Options{}); n != 2 {
		t.Errorf("Unchecked = %d, want 2", n)
	}
	tally.Summary()
	if !strings.Contains(out.String(), "FAIL uv check: exit 1\n") || !strings.Contains(out.String(), "failed: uv check, npm check\n") {
		t.Errorf("output %q", out.String())
	}
	if n := apply.Unchecked(&out, rep, apply.Options{Named: true}); n != 0 {
		t.Errorf("a named run counts %d", n)
	}
}
