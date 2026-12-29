// Package apply updates the rows a report found actionable: it selects them, holds back what
// brew would otherwise move, runs each manager's Update and re-reads the installed version.
package apply

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Options are the apply verb's flags.
type Options struct {
	// Major also takes major targets.
	Major bool
	// Named is set when the user named tools: a named row that is not applied is a refusal.
	Named bool
	// Holds are the holds file's entries, for what a cleanup must not remove.
	Holds hold.File
	// Live is the terminal each update and stage shows its output on; nil collects it.
	Live *os.File
}

// Item is one update to run.
type Item struct {
	Row report.Row
	// Target is the version to install; empty means the manager's own latest.
	Target string
}

// Refusal is a named row that is not applied, with the reason printed for it.
type Refusal struct {
	Row    report.Row
	Reason string
}

// Plan is what Select decided.
type Plan struct {
	Todo    []Item
	Refused []Refusal
	// NeedMajor lists unnamed rows only --major would update.
	NeedMajor []report.Row
}

const laterReason = "not applied: another copy is first on PATH"

// nightlyOK are the flags a named nightly row may carry and still be applied.
var nightlyOK = []string{"nightly", "hold-expired", "duplicate"}

// Select picks the rows to update: actionable ones (their major target with --major), major-only
// ones with --major, and a named nightly row. Other named rows are refused with their reason.
func Select(rep report.Report, o Options) Plan {
	var p Plan
	for _, r := range rep.Actionable {
		if r.Later {
			if o.Named {
				p.Refused = append(p.Refused, Refusal{r, laterReason})
			}
			continue
		}
		t := r.Target
		if o.Major && r.MajorTarget != "" {
			t = r.MajorTarget
		}
		p.Todo = append(p.Todo, Item{Row: r, Target: t})
	}
	for _, r := range rep.Major {
		if r.Target != "" {
			continue
		}
		switch {
		case r.Later:
			if o.Named {
				p.Refused = append(p.Refused, Refusal{r, laterReason})
			}
		case o.Major:
			p.Todo = append(p.Todo, Item{Row: r, Target: r.MajorTarget})
		case o.Named:
			p.Refused = append(p.Refused, Refusal{r, "major " + r.MajorTarget + ": needs --major"})
		default:
			p.NeedMajor = append(p.NeedMajor, r)
		}
	}
	if !o.Named {
		return p
	}
	for _, r := range rep.Info {
		if slices.Contains(r.Flags, "nightly") && !slices.ContainsFunc(r.Flags, func(f string) bool { return !slices.Contains(nightlyOK, f) }) {
			p.Todo = append(p.Todo, Item{Row: r})
			continue
		}
		p.Refused = append(p.Refused, Refusal{r, reason(r)})
	}
	return p
}

func reason(r report.Row) string {
	s := "not applied"
	if len(r.Flags) > 0 {
		s += " [" + strings.Join(r.Flags, ",") + "]"
	}
	if r.Note != "" {
		s += ": " + r.Note
	}
	return s
}

// Prepare clears what a died run left, under the lock: scratch builds and recorded brew pins.
func Prepare(ctx context.Context, ms []manager.Manager) error {
	var errs []error
	for _, m := range ms {
		if j, ok := m.(manager.Janitor); ok {
			errs = append(errs, j.Cleanup(ctx))
		}
		if p, ok := m.(manager.Pinner); ok {
			errs = append(errs, p.Restore(ctx))
		}
	}
	return errors.Join(errs...)
}

// stageTimeout bounds one refresh or cleanup, so a hung one cannot hold the apply lock for good.
const stageTimeout = 15 * time.Minute

// Refresh runs each manager's own update before the report and returns how many failed.
func Refresh(ctx context.Context, w io.Writer, ms []manager.Manager, o Options) int {
	return hostWide(ctx, w, ms, o, "refresh", func(m manager.Manager) func(context.Context) (string, error) {
		if r, ok := m.(manager.Refresher); ok {
			return r.Refresh
		}
		return nil
	})
}

// Finish runs each manager's cleanup after the updates and returns how many failed.
func Finish(ctx context.Context, w io.Writer, ms []manager.Manager, rep report.Report, o Options) int {
	return hostWide(ctx, w, ms, o, "cleanup", func(m manager.Manager) func(context.Context) (string, error) {
		if f, ok := m.(manager.Finisher); ok {
			return keepingHeld(m, f, rep, o)
		}
		return nil
	})
}

// keepingHeld pins held tools around a pinner's cleanup, which would otherwise remove one that
// nothing depends on. The report omits a current dependency, so the holds file is read too.
func keepingHeld(m manager.Manager, f manager.Finisher, rep report.Report, o Options) func(context.Context) (string, error) {
	pn, ok := m.(manager.Pinner)
	if !ok {
		return f.Finish
	}
	return func(ctx context.Context) (out string, err error) {
		names := holdBack(rep, Plan{}, m.ID(), Options{Major: true})
		if v, ok := m.(manager.Versioner); ok {
			for _, h := range o.Holds.Holds {
				if (h.Manager == "" || h.Manager == m.ID()) && !h.Expired(time.Now()) && !slices.Contains(names, h.Tool) {
					if _, err := v.InstalledVersion(ctx, h.Tool); err == nil {
						names = append(names, h.Tool)
					}
				}
			}
		}
		if len(names) == 0 {
			return f.Finish(ctx)
		}
		// Deferred first: a failed pin has already recorded the prior set, and maybe pinned some.
		defer func() { err = errors.Join(err, pn.Restore(context.WithoutCancel(ctx))) }()
		if err := pn.Pin(ctx, names); err != nil {
			return "", fmt.Errorf("pin held: %w", err)
		}
		return f.Finish(ctx)
	}
}

// hostWide runs one stage per manager that has it. A named apply touches only what was named,
// so it runs none.
func hostWide(ctx context.Context, w io.Writer, ms []manager.Manager, o Options, stage string, of func(manager.Manager) func(context.Context) (string, error)) (failed int) {
	for _, m := range ms {
		run := of(m)
		if run == nil || o.Named || ctx.Err() != nil {
			continue
		}
		if o.Live != nil {
			fmt.Fprintf(w, "running %s %s\n", m.ID(), stage)
		}
		stageCtx, cancel := context.WithTimeout(ctx, stageTimeout)
		out, err := run(sh.Live(stageCtx, o.Live))
		cancel()
		if errors.Is(err, manager.ErrSkipped) {
			fmt.Fprintf(w, "skipped: %s %s, in use\n", m.ID(), stage)
			continue
		}
		if err != nil {
			fmt.Fprintf(w, "FAIL %s %s: %v\n%s", m.ID(), stage, err, indent(out))
			failed++
			continue
		}
		fmt.Fprintf(w, "ok   %s %s\n%s", m.ID(), stage, indent(out))
	}
	return failed
}

// holdBack lists the formulae a pinner manager must not move: unexpired holds and major-only
// rows (unless --major), minus the ones this run updates itself.
func holdBack(rep report.Report, plan Plan, id string, o Options) []string {
	var names []string
	names = append(names, rep.Held[id]...)
	if !o.Major {
		names = append(names, rep.MajorOnly[id]...)
	}
	for _, r := range rep.Info {
		if r.Manager == id && slices.Contains(r.Flags, "held") {
			names = append(names, r.Tool)
		}
	}
	names = slices.DeleteFunc(names, func(n string) bool {
		return slices.ContainsFunc(plan.Todo, func(it Item) bool { return it.Row.Manager == id && it.Row.Tool == n })
	})
	slices.Sort(names)
	return slices.Compact(names)
}

// Run applies the plan's items one by one, printing a line each, and returns how many failed.
// A failure does not stop the run. Brew-style pins are put back whatever happens.
func Run(ctx context.Context, w io.Writer, byID map[string]manager.Manager, rep report.Report, plan Plan, o Options) (failed int) {
	pinned, noPin := map[string]bool{}, map[string]bool{}
	for _, it := range plan.Todo {
		id := it.Row.Manager
		pn, ok := byID[id].(manager.Pinner)
		if !ok || pinned[id] {
			continue
		}
		pinned[id] = true
		pinErr := pn.Pin(ctx, holdBack(rep, plan, id, o))
		if pinErr != nil {
			fmt.Fprintf(w, "FAIL %s pins: %v\n", id, pinErr)
			failed++
			noPin[id] = true
		}
		defer func() {
			if err := pn.Restore(context.WithoutCancel(ctx)); err != nil {
				fmt.Fprintf(w, "FAIL %s pin restore: %v\n", id, err)
				failed++
			}
		}()
	}
	for _, it := range plan.Todo {
		if ctx.Err() != nil {
			fmt.Fprintln(w, "interrupted")
			return failed + 1
		}
		if noPin[it.Row.Manager] {
			fmt.Fprintf(w, "FAIL %s: not updated: its pins could not be set\n", it.Row.Key)
			failed++
			continue
		}
		if !applyOne(ctx, w, byID[it.Row.Manager], it, o.Live) {
			failed++
		}
	}
	return failed
}

func applyOne(ctx context.Context, w io.Writer, m manager.Manager, it Item, live *os.File) (ok bool) {
	r := it.Row
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(w, "FAIL %s: panic: %v\n", r.Key, p)
			ok = false
		}
	}()
	if live != nil {
		fmt.Fprintf(w, "updating %s from %s\n", r.Key, r.Installed)
	}
	out, err := m.Update(sh.Live(ctx, live), r.Pkg(), it.Target)
	printSudo(w, out)
	switch {
	case errors.Is(err, manager.ErrSkipped):
		fmt.Fprintf(w, "skipped: running %s\n", r.Key)
		return true
	case err != nil:
		fmt.Fprintf(w, "FAIL %s: %v\n%s", r.Key, err, indent(out))
		return false
	}
	after, err := verify(ctx, m, it)
	if err != nil {
		fmt.Fprintf(w, "FAIL %s: %v\n%s", r.Key, err, indent(out))
		return false
	}
	fmt.Fprintf(w, "ok   %s %s -> %s\n", r.Key, r.Installed, after)
	return true
}

// printSudo prints a ready-to-run root line a manager's output carries; deckhand never runs it.
func printSudo(w io.Writer, out string) {
	for l := range strings.Lines(out) {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "run: sudo ") {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
}

func indent(out string) string {
	var b strings.Builder
	for l := range strings.Lines(strings.TrimSpace(out)) {
		b.WriteString("  " + l)
		if !strings.HasSuffix(l, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// verify re-reads the installed version after an update. A row with a known version and a target
// must have moved, and never down.
func verify(ctx context.Context, m manager.Manager, it Item) (string, error) {
	if v, ok := m.(manager.Versioner); ok {
		after, err := v.InstalledVersion(ctx, it.Row.Tool)
		if err != nil {
			return "", fmt.Errorf("re-read installed: %w", err)
		}
		return CheckMove(m, it.Row.Installed, after, it.Target)
	}
	pkgs, err := m.Installed(ctx)
	if err != nil {
		return "", fmt.Errorf("re-read installed: %w", err)
	}
	i := slices.IndexFunc(pkgs, func(p manager.Pkg) bool { return p.Name == it.Row.Tool })
	if i < 0 {
		i = slices.IndexFunc(pkgs, func(p manager.Pkg) bool {
			return slices.ContainsFunc(it.Row.Bins, func(bin string) bool { return slices.Contains(p.Bins, bin) })
		})
	}
	if i < 0 {
		return "", errors.New("not installed after the update")
	}
	return CheckMove(m, it.Row.Installed, pkgs[i].Version, it.Target)
}

// CheckMove fails an update whose version did not move (when it could and should have), or went down.
func CheckMove(m manager.Manager, before, after, target string) (string, error) {
	known := before != "" && before != report.Unknown
	if known && (after == "" || after == report.Unknown) {
		return after, errors.New("installed version unknown after the update")
	}
	// A target equal to the installed version is a rebuild (an AppImage): nothing can move.
	if known && target != "" && target != before && after == before {
		return after, fmt.Errorf("no move: still %s", before)
	}
	var ord manager.Orderer = manager.Semver{}
	if o, ok := m.(manager.Orderer); ok {
		ord = o
	}
	if c, ok := ord.Compare(after, before); known && ok && c < 0 {
		return after, fmt.Errorf("went down: %s -> %s", before, after)
	}
	return after, nil
}

// Tally passes apply's output through, counts the rows and remembers what failed, so the run can
// end on both: a consumer that keeps only the tail of the output still sees them.
type Tally struct {
	W                io.Writer
	failed           []string
	updated, skipped int
}

func (t *Tally) Write(p []byte) (int, error) {
	first, _, _ := strings.Cut(string(p), "\n")
	switch {
	case strings.HasPrefix(first, "FAIL "):
		name, _, _ := strings.Cut(strings.TrimPrefix(first, "FAIL "), ": ")
		t.failed = append(t.failed, name)
	case strings.HasPrefix(first, "ok   ") && strings.Contains(first, " -> "): // a stage line has no arrow
		t.updated++
	case strings.HasPrefix(first, "skipped: running "):
		t.skipped++
	}
	return t.W.Write(p)
}

// Summary prints `updated N, skipped M` over the rows, then what failed, if anything did.
func (t *Tally) Summary() {
	fmt.Fprintf(t.W, "updated %d, skipped %d\n", t.updated, t.skipped)
	if len(t.failed) > 0 {
		fmt.Fprintf(t.W, "failed: %s\n", strings.Join(t.failed, ", "))
	}
}

// Unchecked prints and counts the managers an unnamed run could not list or look up: their updates
// are unknown, so the run is not a success.
func Unchecked(w io.Writer, rep report.Report, o Options) int {
	if o.Named {
		return 0
	}
	n := 0
	for _, m := range rep.Managers {
		if e := cmp.Or(m.Error, m.LatestError); e != "" {
			fmt.Fprintf(w, "FAIL %s check: %s\n", m.ID, e)
			n++
		}
	}
	return n
}

// Preview prints what an apply would run, without running any of it.
func Preview(w io.Writer, ms []manager.Manager, plan Plan, o Options) {
	stage := func(name string, has func(manager.Manager) bool) {
		for _, m := range ms {
			if !o.Named && has(m) {
				fmt.Fprintf(w, "would run %s %s\n", m.ID(), name)
			}
		}
	}
	stage("refresh", func(m manager.Manager) bool { _, ok := m.(manager.Refresher); return ok })
	for _, it := range plan.Todo {
		t := it.Target
		if t == "" {
			t = "latest"
		}
		fmt.Fprintf(w, "would update %s %s -> %s\n", it.Row.Key, it.Row.Installed, t)
	}
	stage("cleanup", func(m manager.Manager) bool { _, ok := m.(manager.Finisher); return ok })
}
