package report_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
)

type panicManager struct{ table }

func (panicManager) Installed(context.Context) ([]manager.Pkg, error) { panic("broken") }

func TestJSONKeysAndInstalledPanic(t *testing.T) {
	t.Parallel()
	rep, err := report.Collect(t.Context(), report.Options{Managers: []manager.Manager{
		panicManager{table{id: "broken"}}, table{id: "working"},
	}})
	if err != nil || !rep.Degraded || len(rep.Managers) != 2 || !strings.Contains(rep.Managers[0].Error, "panic: broken") {
		t.Fatalf("panic report = %+v, %v", rep, err)
	}
	var buf bytes.Buffer
	if err := report.WriteJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"actionable", "major", "info", "current", "managers", "degraded"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("missing JSON key %s", k)
		}
	}
}

// table is a manager over fixed versions: the report's bucketing is pure logic, the managers' real
// CLIs are exercised in their own packages.
type table struct {
	id   string
	pkgs []manager.Pkg
	all  []string
	fail map[string]error
}

func (t table) ID() string                                                { return t.id }
func (table) Detect() bool                                                { return true }
func (table) Prefixes() []string                                          { return nil }
func (t table) Installed(context.Context) ([]manager.Pkg, error)          { return t.pkgs, nil }
func (table) Update(context.Context, manager.Pkg, string) (string, error) { return "", nil }
func (t table) Latest(_ context.Context, p manager.Pkg, ceil string) (manager.Release, error) {
	if err := t.fail[p.Name]; err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(manager.Semver{}, t.all, ceil), nil
}

func collect(t *testing.T, m manager.Manager, holds hold.File, filters ...string) report.Report {
	t.Helper()
	rep, err := report.Collect(t.Context(), report.Options{
		Managers: []manager.Manager{m}, Holds: holds, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Filters: filters,
	})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func pkg(name, ver string) manager.Pkg {
	return manager.Pkg{Name: name, Version: ver, Bins: []string{name}}
}

func TestBuckets(t *testing.T) {
	t.Parallel()
	m := table{id: "t", all: []string{"0.17.8", "0.17.9", "0.18.2"}, pkgs: []manager.Pkg{
		pkg("minor", "0.17.8"), pkg("current", "0.18.2"), pkg("ahead", "0.19.0"), pkg("odd", "(devel)"),
	}}
	rep := collect(t, m, hold.File{})
	if len(rep.Actionable) != 1 || rep.Actionable[0].Tool != "minor" || rep.Actionable[0].Target != "0.17.9" ||
		rep.Actionable[0].MajorTarget != "0.18.2" {
		t.Errorf("actionable = %+v", rep.Actionable)
	}
	if len(rep.Major) != 1 || len(rep.Current) != 1 || len(rep.Info) != 2 {
		t.Errorf("major %d current %d info %d", len(rep.Major), len(rep.Current), len(rep.Info))
	}
	if rep.ExitCode() != 1 {
		t.Error("an actionable row exits 1")
	}
}

func TestHoldsCapAndSkip(t *testing.T) {
	t.Parallel()
	m := table{id: "t", all: []string{"1.0.0", "1.1.0", "1.2.0"}, pkgs: []manager.Pkg{pkg("a", "1.0.0"), pkg("b", "1.0.0"), pkg("c", "1.0.0")}}
	rep := collect(t, m, hold.File{Holds: []hold.Hold{
		{Tool: "a", Max: "1.1.0"}, {Tool: "b", Skip: true}, {Tool: "c", Max: "1.0.0"},
	}})
	byTool := map[string]report.Row{}
	for _, b := range [][]report.Row{rep.Actionable, rep.Info, rep.Current} {
		for _, r := range b {
			byTool[r.Tool] = r
		}
	}
	if byTool["a"].Target != "1.1.0" || byTool["a"].MajorTarget != "" {
		t.Errorf("a: %+v", byTool["a"])
	}
	if len(rep.Info) != 2 || byTool["b"].Flags[0] != "held" || byTool["c"].Flags[0] != "held" {
		t.Errorf("b and c are held info rows: %+v", rep.Info)
	}
}

// judge is a manager that decides outdatedness itself, as selfupd, android and bun do.
type judge struct {
	manager.Judge
	table
}

func (judge) Latest(context.Context, manager.Pkg, string) (manager.Release, error) {
	return manager.Release{Decided: true, Outdated: true, Target: "2.0.0", Overall: "2.0.0"}, nil
}

type unknownTargetJudge struct{ judge }

func (unknownTargetJudge) Latest(context.Context, manager.Pkg, string) (manager.Release, error) {
	return manager.Release{Decided: true, Outdated: true, Target: "1.0.0", Overall: "9.0.0"}, nil
}

func TestDecidedUnknownTargetRespectsHold(t *testing.T) {
	t.Parallel()
	m := unknownTargetJudge{judge{id: "self", pkgs: []manager.Pkg{pkg("tool", "1.0.0")}}}
	rep := collect(t, m, hold.File{Holds: []hold.Hold{{Tool: "tool", Max: "1.0.0"}}})
	if len(rep.Actionable) != 0 || len(rep.Info) != 1 || !slices.Contains(rep.Info[0].Flags, "held") {
		t.Errorf("held unknown target: %+v", rep)
	}
}

func TestDecidedVerdictsKeepHoldsAndMajorGate(t *testing.T) {
	t.Parallel()
	m := judge{id: "j", pkgs: []manager.Pkg{pkg("tool", "1.9.0")}}
	rep := collect(t, m, hold.File{})
	if len(rep.Actionable) != 0 || len(rep.Major) != 1 || rep.Major[0].MajorTarget != "2.0.0" {
		t.Errorf("a major verdict needs --major: actionable %+v major %+v", rep.Actionable, rep.Major)
	}
	rep = collect(t, m, hold.File{Holds: []hold.Hold{{Manager: "j", Tool: "tool", Max: "1.9.5"}}})
	if len(rep.Actionable)+len(rep.Major) != 0 || len(rep.Info) != 1 || !slices.Contains(rep.Info[0].Flags, "held") {
		t.Errorf("a held tool stays below its ceiling: %+v", rep)
	}
}

func TestLookupFailureKeepsTheRowAndFilterRejectsTypos(t *testing.T) {
	t.Parallel()
	m := table{id: "t", all: []string{"1.0.0"}, pkgs: []manager.Pkg{pkg("a", "1.0.0")}, fail: map[string]error{"a": errors.New("boom")}}
	rep := collect(t, m, hold.File{}, "t:a")
	if rep.Managers[0].LatestError == "" || !rep.Degraded || rep.ExitCode() != 0 {
		t.Errorf("a registry failure marks the manager and never sets exit 1: %+v", rep)
	}
	_, err := report.Collect(t.Context(), report.Options{Managers: []manager.Manager{m}, Filters: []string{"nope"}})
	if !errors.Is(err, report.ErrNoTool) {
		t.Errorf("err = %v", err)
	}
}

func TestBlockedByDependency(t *testing.T) {
	t.Parallel()
	app := pkg("app", "1.0.0")
	app.Meta = map[string]string{"deps": "dep"}
	m := table{id: "t", all: []string{"1.0.0", "1.1.0", "2.0.0"}, pkgs: []manager.Pkg{app, pkg("dep", "1.1.0")}}
	note := func(rep report.Report) string {
		for _, r := range rep.Info {
			if r.Tool == "app" && slices.Contains(r.Flags, "blocked") {
				return r.Note
			}
		}
		return ""
	}
	if n := note(collect(t, m, hold.File{})); n != "blocked by major on dep" {
		t.Errorf("major dep without --major: %q", n)
	}
	rep, err := report.Collect(t.Context(), report.Options{Managers: []manager.Manager{m}, Major: true, Now: time.Now()})
	if err != nil || note(rep) != "" {
		t.Errorf("--major clears the block: %v %+v", err, rep.Info)
	}
	if n := note(collect(t, m, hold.File{Holds: []hold.Hold{{Tool: "dep", Skip: true}}})); n != "blocked by hold on dep" {
		t.Errorf("held dep: %q", n)
	}
	if rep := collect(t, m, hold.File{Holds: []hold.Hold{{Tool: "dep", Skip: true}}}, "t:app"); len(rep.Held["t"]) != 1 {
		t.Errorf("Held names the hold before any filter: %v", rep.Held)
	}
}

func TestInfoRowsForUnorderableAndFailedLookups(t *testing.T) {
	t.Parallel()
	m := table{
		id: "t", all: []string{"0.4.22+2"}, pkgs: []manager.Pkg{pkg("build", "0.4.22+1"), pkg("down", "1.0.0")},
		fail: map[string]error{"down": errors.New("404")},
	}
	rep := collect(t, m, hold.File{})
	if len(rep.Info) != 2 || len(rep.Actionable) != 0 || len(rep.Current) != 0 {
		t.Errorf("+build and a failed lookup are info: %+v", rep)
	}
}

func TestMajorOnlySurvivesAFilterAndDependenciesStayResolved(t *testing.T) {
	t.Parallel()
	app := pkg("app", "1.0.0")
	app.Meta = map[string]string{"deps": "dep"}
	m := table{id: "t", all: []string{"1.0.0", "2.0.0"}, pkgs: []manager.Pkg{app, pkg("dep", "1.0.0")}}
	rep := collect(t, m, hold.File{}, "t:app")
	if !slices.Contains(rep.MajorOnly["t"], "dep") || len(rep.Info) != 1 || rep.Info[0].Note != "blocked by major on dep" {
		t.Errorf("MajorOnly = %v, info = %+v", rep.MajorOnly, rep.Info)
	}
}

func TestOnlyUnownedAnsweringIsNoManager(t *testing.T) {
	t.Parallel()
	_, err := report.Collect(t.Context(), report.Options{Managers: []manager.Manager{table{id: "unowned"}}})
	if !errors.Is(err, report.ErrNoManager) {
		t.Errorf("err = %v", err)
	}
}

func TestDuplicateNamesTheFirstOnPathAndMarksTheOther(t *testing.T) {
	t.Setenv("PATH", "/a:/b")
	mk := func(id, dir string) table {
		p := pkg("claude", "1.0.0")
		p.Paths = map[string]string{"claude": dir + "/claude"}
		return table{id: id, all: []string{"1.0.0"}, pkgs: []manager.Pkg{p}}
	}
	rep, err := report.Collect(t.Context(), report.Options{Managers: []manager.Manager{mk("x", "/b"), mk("y", "/a")}, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's paths do not exist, so both rows are ghosts in info.
	if len(rep.Info) != 2 {
		t.Fatalf("info = %+v", rep.Info)
	}
	for _, r := range rep.Info {
		if r.Note != "y:claude is first on PATH" || !slices.Contains(r.Flags, "duplicate") || r.Later != (r.Manager == "x") {
			t.Errorf("%s: %+v", r.Key, r)
		}
	}
	rep, err = report.Collect(t.Context(), report.Options{Managers: []manager.Manager{mk("x", "/b"), mk("y", "/a")}, Now: time.Now(), Filters: []string{"x:claude"}})
	if err != nil || len(rep.Info) != 1 || !rep.Info[0].Later {
		t.Errorf("naming the later copy still marks it: %v %+v", err, rep)
	}
}

func TestInfoLatestShowsLatestWithoutTarget(t *testing.T) {
	t.Parallel()
	p := pkg("s", "1.0")
	p.Flags = []string{"system"}
	p.Meta = map[string]string{"info_latest": "1"}
	q := pkg("plain", "1.0")
	q.Flags = []string{"system"}
	rep := collect(t, table{id: "t", all: []string{"1.0", "2.0"}, pkgs: []manager.Pkg{p, q}}, hold.File{})
	if len(rep.Info) != 2 || len(rep.Actionable) != 0 {
		t.Fatalf("rep = %+v", rep)
	}
	for _, r := range rep.Info {
		if (r.Tool == "s") != (r.Latest == "2.0") || r.Target != "" {
			t.Errorf("row = %+v", r)
		}
	}
}

func TestBucketUpToDateInfoRowIsCurrent(t *testing.T) {
	var rep report.Report
	report.Bucket(&rep, report.Row{Installed: "2.78", Latest: "2.78", Flags: []string{"system"}})
	report.Bucket(&rep, report.Row{Installed: "2.78", Latest: "2.79", Flags: []string{"system"}})
	report.Bucket(&rep, report.Row{Installed: "1.0", Latest: "1.0", Flags: []string{"system"}, Note: "repo failed"})
	report.Bucket(&rep, report.Row{Installed: "0.1.6", Latest: "0.1.6", Flags: []string{"self"}, Note: "timer upgrades it"})
	report.Bucket(&rep, report.Row{Installed: "0.1.6", Latest: "0.1.6", Flags: []string{"self", "lookup-failed"}, Note: "failed"})
	if len(rep.Current) != 2 || len(rep.Info) != 3 {
		t.Fatalf("current %d info %d", len(rep.Current), len(rep.Info))
	}
}

func TestTimingsNameEveryManagerAndLookup(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	_, err := report.Collect(t.Context(), report.Options{
		Managers: []manager.Manager{table{id: "t", all: []string{"1.0", "2.0"}, pkgs: []manager.Pkg{pkg("a", "1.0")}}},
		Now:      time.Now(), Timings: &buf,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"installed t ", "lookup    t:a ", "total ", "(1 lookups)"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("timings lack %q:\n%s", want, buf.String())
		}
	}
}

func TestRowsPrintByKey(t *testing.T) {
	t.Parallel()
	rep := collect(t, table{id: "t", all: []string{"1.0"}, pkgs: []manager.Pkg{pkg("b", "1.0"), pkg("c", "1.0"), pkg("a", "1.0")}}, hold.File{})
	var got []string
	for _, r := range rep.Current {
		got = append(got, r.Tool)
	}
	if strings.Join(got, ",") != "a,b,c" {
		t.Errorf("current = %v", got)
	}
}

func TestTextOmitsPinsAheadBuildsAndUnjudgedSelfUpdaters(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	rep := report.Report{Info: []report.Row{
		{Key: "rustup:1.100.1", Installed: "1.100.1", Latest: "unknown", Flags: []string{"pinned"}},
		{Key: "self:cursor-agent", Installed: "2026.12.20", Latest: "unknown", Flags: []string{"self"}},
		{Key: "go:toml-test", Installed: "v2.2.1-0.20260711225520-9eef1b959e04", Latest: "v2.2.0", Flags: []string{"ahead"}},
	}}
	report.WriteText(&buf, rep, false)
	if buf.Len() != 0 {
		t.Errorf("default output lists a pin: %q", buf.String())
	}
	report.WriteText(&buf, rep, true)
	_, pin, _ := strings.Cut(buf.String(), "rustup:")
	pin, _, _ = strings.Cut(pin, "\n")
	if !strings.Contains(buf.String(), "self:cursor-agent") || strings.Contains(pin, "->") || strings.Contains(pin, "unknown") {
		t.Errorf("--all pinned row = %q", buf.String())
	}
}

type slowManager struct {
	table
	release chan struct{}
}

func (m slowManager) Installed(context.Context) ([]manager.Pkg, error) {
	select {
	case <-m.release:
	case <-time.After(20 * time.Second):
	}
	return m.pkgs, nil
}

func TestWaitingNamesTheManagersStillPending(t *testing.T) {
	t.Parallel()
	slow := slowManager{table{id: "slow"}, make(chan struct{})}
	var last []string
	released := false
	_, err := report.Collect(t.Context(), report.Options{
		Managers: []manager.Manager{table{id: "quick"}, slow},
		// Collect calls this under a lock, so the variables need none.
		Waiting: func(pending []string) {
			last = pending
			if !released && slices.Equal(pending, []string{"slow"}) {
				released = true
				close(slow.release)
			}
		},
	})
	if err != nil || !released || len(last) != 0 {
		t.Errorf("released %v, last %v, %v", released, last, err)
	}
}
