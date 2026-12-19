package report_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
)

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

func collect(t *testing.T, m table, holds hold.File, filters ...string) report.Report {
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
