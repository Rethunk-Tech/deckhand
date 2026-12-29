// Package report turns managers' installed packages and latest releases into the bucketed report.
package report

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	httpkit "github.com/Rethunk-Tech/go-httpkit"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

// Unknown is the Latest of a row whose registry answer is missing.
const Unknown = "unknown"

// Row is one tool in the report.
type Row struct {
	Key         string   `json:"key"`
	Tool        string   `json:"tool"`
	Manager     string   `json:"manager"`
	Installed   string   `json:"installed"`
	Latest      string   `json:"latest"`
	Target      string   `json:"target,omitempty"`
	MajorTarget string   `json:"major_target,omitempty"`
	Bins        []string `json:"bins,omitempty"`
	Flags       []string `json:"flags,omitempty"`
	Note        string   `json:"note,omitempty"`
	// Later marks the side of a duplicate that is later on PATH: apply leaves it alone.
	Later bool `json:"later,omitempty"`
	pkg   manager.Pkg
}

// ManagerStatus records how one detected manager fared.
type ManagerStatus struct {
	ID          string `json:"id"`
	Error       string `json:"error,omitempty"`
	LatestError string `json:"latest_error,omitempty"`
}

// Report is the bucketed result; every row is in exactly one of Actionable, Major (also in
// Actionable when it has both targets), Info or Current.
type Report struct {
	Actionable []Row           `json:"actionable"`
	Major      []Row           `json:"major"`
	Info       []Row           `json:"info"`
	Current    []Row           `json:"current"`
	Managers   []ManagerStatus `json:"managers"`
	Degraded   bool            `json:"degraded"`
	// Held maps a manager id to the tools its unexpired holds name, before any filter: apply pins
	// them in a manager that can, so a named upgrade cannot move a held dependency.
	Held map[string][]string `json:"-"`
	// MajorOnly maps a manager id to the tools whose only update is a major one, before any
	// filter: apply pins them so a named upgrade cannot pull them across a major.
	MajorOnly map[string][]string `json:"-"`
}

// infoFlags always send a row to info.
var infoFlags = []string{"ghost", "service", "branch-build", "self", "untracked", "unresearched", "unowned", "pinned", "system", "nightly", "blocked", "lookup-failed"}

// Options configure Collect.
type Options struct {
	Managers []manager.Manager
	Holds    hold.File
	Now      time.Time
	// Filters are [MANAGER:]TOOL; empty means every tool.
	Filters []string
	// Timings, when set, receives where the run spent its wall time (--timings).
	Timings io.Writer
	// Waiting, when set, is told the managers still listing or looking up, each time that changes.
	Waiting func(pending []string)
	// Major is set by `apply --major`: a major update of a dependency clears `blocked by major`.
	Major bool
}

// maxLookups bounds the registry lookups in flight.
const maxLookups = 24

// addLookups adds a row for each filter no row matches, from a manager that can look one tool up
// (dnf: a name rpm owns reports current and `system`). A filter qualified with another manager is left alone.
func addLookups(ctx context.Context, rows []Row, o Options) []Row {
	for _, f := range o.Filters {
		mgr, tool, qualified := strings.Cut(f, ":")
		if !qualified {
			mgr, tool = "", f
		}
		if slices.ContainsFunc(rows, func(r Row) bool {
			return Named(r, []string{f})
		}) {
			continue
		}
		for _, m := range o.Managers {
			lk, ok := m.(manager.Looker)
			if !ok || (mgr != "" && mgr != m.ID()) {
				continue
			}
			if p, ok := lk.Lookup(ctx, tool); ok {
				r := newRow(m, p)
				r.Latest = r.Installed
				rows = append(rows, r)
				break
			}
		}
	}
	return rows
}

// ErrNoTool is returned when a filter matches nothing.
var ErrNoTool = errors.New("no tool named")

// ErrNoManager is returned when no manager answered.
var ErrNoManager = errors.New("no manager answered")

type listed struct {
	m    manager.Manager
	pkgs []manager.Pkg
	err  error
}

// Collect builds the report.
func Collect(ctx context.Context, o Options) (Report, error) {
	t := newTimings(o.Timings)
	defer t.write(o.Timings)
	lists := make([]listed, len(o.Managers))
	done := make([]chan struct{}, len(o.Managers))
	var wg sync.WaitGroup
	w := &waiting{n: map[string]int{}, tell: o.Waiting}
	for i, m := range o.Managers {
		done[i] = make(chan struct{})
		listed1 := w.start(m.ID())
		wg.Go(func() {
			defer close(done[i])
			defer listed1()
			lists[i] = listed{m: m}
			defer recoverInto(&lists[i].err)
			defer t.since(false, m.ID(), time.Now())
			lists[i].pkgs, lists[i].err = m.Installed(ctx)
		})
	}
	sem := make(chan struct{}, maxLookups)
	spec := speculate(ctx, lists, done, sem, o, t, w)
	wg.Wait()
	t.markListed()

	var rep Report
	rep.Managers = []ManagerStatus{}
	claimed := map[string]bool{}
	var fence manager.Fence
	for _, l := range lists {
		fence.All = append(fence.All, l.m.Prefixes()...)
		if l.err != nil {
			fence.Failed = append(fence.Failed, l.m.Prefixes()...)
		}
	}
	var rows []Row
	answered := 0 // real managers only: the unowned scanner always answers
	for _, l := range lists {
		st := ManagerStatus{ID: l.m.ID()}
		if l.err != nil {
			st.Error = l.err.Error()
			rep.Degraded = true
		} else {
			if l.m.ID() != "unowned" {
				answered++
			}
			if sc, ok := l.m.(manager.Scanner); ok {
				l.pkgs = sc.Scan(claimed, fence)
			}
			for _, p := range claim(l.pkgs, claimed) {
				rows = append(rows, newRow(l.m, p))
			}
		}
		rep.Managers = append(rep.Managers, st)
	}
	if answered == 0 {
		return rep, ErrNoManager
	}
	rows = addLookups(ctx, rows, o)
	rep.Held = heldTools(rows, o)
	rep.Degraded = rep.Degraded || anyDegraded(rows)
	// Before the filter: a named row is still the later copy of one the filter drops.
	markDuplicates(rows, os.Getenv("PATH"))
	selected, err := filter(rows, o.Filters, rep.Managers)
	if err != nil {
		return rep, err
	}
	// A named row is judged against its dependencies, so those are resolved too even when filtered out.
	rows = withDeps(selected, rows)

	byID := map[string]manager.Manager{}
	for _, m := range o.Managers {
		byID[m.ID()] = m
	}
	latestErr := make([]error, len(rows))
	specs := spec()
	for i := range rows {
		if s, ok := specs[rows[i].Key]; ok && reflect.DeepEqual(s.pre, rows[i]) {
			rows[i], latestErr[i] = s.row, s.err
			continue
		}
		looked := w.start(rows[i].Manager)
		wg.Go(func() {
			defer looked()
			sem <- struct{}{}
			defer func() { <-sem }()
			defer recoverInto(&latestErr[i])
			latestErr[i] = resolve(ctx, byID[rows[i].Manager], &rows[i], o, t)
		})
	}
	wg.Wait()
	for i, e := range latestErr {
		if e != nil && !isRowError(e) {
			setLatestError(&rep, rows[i].Manager, e)
		}
	}
	annotateBlocked(rows, o.Major)
	rep.MajorOnly = majorOnly(rows)
	rep.Actionable, rep.Major, rep.Info, rep.Current = []Row{}, []Row{}, []Row{}, []Row{}
	for _, r := range rows[:len(selected)] {
		bucket(&rep, r)
	}
	sortRows(&rep)
	return rep, nil
}

// waiting counts each manager's listing and lookups in flight.
type waiting struct {
	mu   sync.Mutex
	n    map[string]int
	tell func([]string)
}

// start counts one in and returns what counts it out.
func (w *waiting) start(id string) func() {
	if w.tell == nil {
		return func() {}
	}
	w.add(id, 1)
	return func() { w.add(id, -1) }
}

func (w *waiting) add(id string, d int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.n[id] += d; w.n[id] == 0 {
		delete(w.n, id)
	}
	w.tell(slices.Sorted(maps.Keys(w.n)))
}

// sortRows orders every bucket by key: managers list in their own order (self walks a map).
func sortRows(rep *Report) {
	byKey := func(a, b Row) int { return strings.Compare(a.Key, b.Key) }
	for _, rs := range []*[]Row{&rep.Actionable, &rep.Major, &rep.Info, &rep.Current} {
		slices.SortStableFunc(*rs, byKey)
	}
}

// specRow is a row resolved before every manager listed: pre is the row it started from.
type specRow struct {
	pre, row Row
	err      error
}

// speculate resolves each manager's rows as soon as it and every manager before it in claim order
// have listed, instead of after the slowest. The returned wait gives those rows by key; Collect
// keeps one only when its final pre-resolve row is identical, so the report cannot change. The
// unowned Scanner needs every fence and stops the walk. A filtered run resolves only the rows a
// filter names; their dependencies are resolved after listing, as before.
func speculate(ctx context.Context, lists []listed, done []chan struct{}, sem chan struct{}, o Options, t *timings, w *waiting) func() map[string]*specRow {
	out := map[string]*specRow{}
	var wg sync.WaitGroup
	walked := make(chan struct{})
	go func() {
		defer close(walked)
		claimed := map[string]bool{}
		for i := range lists {
			<-done[i]
			l := lists[i]
			if _, scan := l.m.(manager.Scanner); scan || l.err != nil {
				return
			}
			for _, p := range claim(l.pkgs, claimed) {
				s := &specRow{pre: newRow(l.m, p)}
				if !Named(s.pre, o.Filters) {
					continue
				}
				out[s.pre.Key] = s
				s.row = s.pre
				s.row.Flags = slices.Clone(s.pre.Flags)
				m := l.m
				looked := w.start(m.ID())
				wg.Go(func() {
					defer looked()
					sem <- struct{}{}
					defer func() { <-sem }()
					defer recoverInto(&s.err)
					s.err = resolve(ctx, m, &s.row, o, t)
				})
			}
		}
	}()
	return func() map[string]*specRow {
		<-walked
		wg.Wait()
		return out
	}
}

func anyDegraded(rows []Row) bool {
	return slices.ContainsFunc(rows, func(r Row) bool { return r.pkg.Meta["degraded"] != "" })
}

func majorOnly(rows []Row) map[string][]string {
	out := map[string][]string{}
	for _, r := range rows {
		if r.Target == "" && r.MajorTarget != "" {
			out[r.Manager] = append(out[r.Manager], r.Tool)
		}
	}
	return out
}

// withDeps returns selected followed by every row of all it depends on, transitively.
func withDeps(selected, all []Row) []Row {
	out := slices.Clone(selected)
	have := map[string]bool{}
	for _, r := range out {
		have[r.Key] = true
	}
	byKey := map[string]Row{}
	for _, r := range all {
		byKey[r.Key] = r
	}
	for i := 0; i < len(out); i++ {
		for dep := range strings.SplitSeq(out[i].pkg.Meta["deps"], ",") {
			k := out[i].Manager + ":" + dep
			if d, ok := byKey[k]; dep != "" && ok && !have[k] {
				have[k] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// Pkg is the manager's own record of the row, which its Update takes.
func (r Row) Pkg() manager.Pkg { return r.pkg }

func heldTools(rows []Row, o Options) map[string][]string {
	out := map[string][]string{}
	for _, r := range rows {
		if h, ok := o.Holds.Find(o.Now, r.Manager, r.Tool, r.Bins...); ok && !h.Expired(o.Now) {
			out[r.Manager] = append(out[r.Manager], r.Tool)
		}
	}
	return out
}

// annotateBlocked marks a row that moves a dependency another row holds back: brew refuses to
// upgrade past a pinned dependency, so the row would fail where the report promised success.
// A major dependency blocks only without --major. Its own dependencies' outdated rows still move.
func annotateBlocked(rows []Row, major bool) {
	byKey := map[string]*Row{}
	for i := range rows {
		byKey[rows[i].Key] = &rows[i]
	}
	for i := range rows {
		r := &rows[i]
		if r.Target == "" && r.MajorTarget == "" {
			continue
		}
		for dep := range strings.SplitSeq(r.pkg.Meta["deps"], ",") {
			d := byKey[r.Manager+":"+dep]
			switch {
			case dep == "" || d == nil:
			case slices.Contains(d.Flags, "held"):
				blockRow(r, "blocked by hold on "+dep)
			case d.MajorTarget != "" && d.Target == "" && !major:
				blockRow(r, "blocked by major on "+dep)
			}
		}
	}
}

func blockRow(r *Row, why string) {
	addFlag(r, "blocked")
	r.Note = joinNote(r.Note, why)
}

func recoverInto(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("panic: %v", r)
	}
}

// isRowError is a lookup failure scoped to one package (a 4xx such as a 404), not the registry being down.
func isRowError(err error) bool {
	var se *httpkit.StatusError
	return errors.As(err, &se) && se.Code >= 400 && se.Code < 500 && se.Code != 429
}

func setLatestError(rep *Report, id string, err error) {
	for i := range rep.Managers {
		if rep.Managers[i].ID == id && rep.Managers[i].LatestError == "" {
			rep.Managers[i].LatestError = err.Error()
			rep.Degraded = true
		}
	}
}

// claim keeps each (bin, path) with the first manager that lists it; a later manager keeps only
// the bins still unclaimed. A package left with no bin is dropped, unless it had none to begin with.
func claim(pkgs []manager.Pkg, claimed map[string]bool) []manager.Pkg {
	var out []manager.Pkg
	var mine []string
	for _, p := range pkgs {
		if len(p.Bins) == 0 {
			out = append(out, p)
			continue
		}
		kept := p.Bins[:0:0]
		for _, b := range p.Bins {
			k := p.Paths[b]
			if k == "" {
				k = b
			}
			if claimed[k] {
				continue
			}
			mine = append(mine, k)
			kept = append(kept, b)
		}
		if len(kept) > 0 {
			p.Bins = kept
			out = append(out, p)
		}
	}
	for _, k := range mine {
		claimed[k] = true
	}
	return out
}

func newRow(m manager.Manager, p manager.Pkg) Row {
	return Row{
		Key: m.ID() + ":" + p.Name, Tool: p.Name, Manager: m.ID(), Installed: p.Version, Latest: Unknown,
		Bins: p.Bins, Flags: slices.Clone(p.Flags), Note: p.Note, pkg: p,
	}
}

// Named reports whether r is selected by filters (every row when there are none), by the rule
// filter applies.
func Named(r Row, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, f := range filters {
		mgr, tool, qualified := strings.Cut(f, ":")
		if !qualified {
			mgr, tool = "", f
		}
		if (mgr == "" || r.Manager == mgr) && (r.Tool == tool || tool != "" && r.pkg.Meta["alias"] == tool || slices.Contains(r.Bins, tool)) {
			return true
		}
	}
	return false
}

func filter(rows []Row, filters []string, ms []ManagerStatus) ([]Row, error) {
	if len(filters) == 0 {
		return rows, nil
	}
	var out []Row
	for _, f := range filters {
		mgr, _, qualified := strings.Cut(f, ":")
		if !qualified {
			mgr = ""
		}
		hit := false
		for _, r := range rows {
			if Named(r, []string{f}) {
				hit = true
				if !slices.ContainsFunc(out, func(o Row) bool { return o.Key == r.Key }) {
					out = append(out, r)
				}
			}
		}
		if !hit {
			for _, s := range ms {
				switch {
				case s.Error != "" && mgr == s.ID:
					return nil, fmt.Errorf("manager %s failed (%s)", s.ID, s.Error)
				case s.Error != "" && mgr == "":
					return nil, fmt.Errorf("unknown: manager %s failed (%s): %w", s.ID, s.Error, ErrNoTool)
				}
			}
			return nil, fmt.Errorf("%w %s", ErrNoTool, f)
		}
	}
	return out, nil
}

// markDuplicates flags rows from two managers sharing a bin name at different paths, names the
// one first on PATH in each note, and marks the other as Later.
func markDuplicates(rows []Row, path string) {
	dirs := filepath.SplitList(path)
	order := func(p string) int {
		if i := slices.Index(dirs, filepath.Dir(p)); i >= 0 {
			return i
		}
		return len(dirs)
	}
	type owner struct {
		row  int
		path string
	}
	seen := map[string]owner{}
	for i, r := range rows {
		for _, b := range r.Bins {
			p := r.pkg.Paths[b]
			if o, ok := seen[b]; ok && o.path != p && p != "" && rows[o.row].Manager != r.Manager {
				first, later := o.row, i
				if order(p) < order(o.path) {
					first, later = i, o.row
				}
				rows[later].Later = true
				for _, j := range []int{o.row, i} {
					addFlag(&rows[j], "duplicate")
					rows[j].Note = joinNote(rows[j].Note, rows[first].Key+" is first on PATH")
				}
				continue
			}
			seen[b] = owner{i, p}
		}
	}
}

// resolve fills a row's Latest, Target, MajorTarget and flags. A non-nil return is a lookup failure
// already recorded on the row.
func resolve(ctx context.Context, m manager.Manager, r *Row, o Options, t *timings) error {
	defer t.since(true, r.Key, time.Now())
	if ghosted(r) {
		addFlag(r, "ghost")
		r.Note = joinNote(r.Note, r.pkg.Meta["ghost_fix"])
		return nil
	}
	h, held := o.Holds.Find(o.Now, r.Manager, r.Tool, r.Bins...)
	if held && h.Expired(o.Now) {
		addFlag(r, "hold-expired")
		held = false
	}
	if held && h.Skip {
		addFlag(r, "held")
		return nil
	}
	if hasInfoFlag(r.Flags) {
		// An info row the manager marks info_latest still shows its latest; it never gets a target.
		if r.pkg.Meta["info_latest"] != "" {
			if rel, err := m.Latest(ctx, r.pkg, ""); err == nil && rel.Overall != "" {
				r.Latest = rel.Overall
			}
		}
		return nil
	}
	ord := newOrdering(m)
	_, semver := ord.Orderer.(manager.Semver)
	ceil, ok := ord.Ceiling(r.Installed)
	if r.Installed == "" || !ok || (semver && strings.Contains(r.Installed, "+")) {
		return unorderable(r)
	}
	capMax := ""
	if held {
		capMax = h.Max
	}
	if capMax != "" {
		setHoldMax(r, capMax)
		if c, ok := ord.Compare(capMax, ceil); ok && c < 0 {
			ceil = capMax
		}
	}
	rel, err := m.Latest(ctx, r.pkg, ceil)
	if err != nil {
		r.Note = joinNote(r.Note, "latest lookup failed: "+err.Error())
		addFlag(r, "lookup-failed")
		return err
	}
	if semver && !rel.Decided && strings.Contains(rel.Overall, "+") {
		return unorderable(r)
	}
	r.Flags = append(r.Flags, rel.Flags...)
	r.Note = joinNote(r.Note, rel.Note)
	r.Latest = cond(rel.Overall == "", Unknown, rel.Overall)
	if rel.Decided {
		if gateDecided(r, ord, &rel, ceil, capMax) {
			return nil
		}
		switch {
		case rel.Outdated && rel.Major:
			r.MajorTarget = rel.Target
		case rel.Outdated:
			r.Target = rel.Target
		}
		return nil
	}
	return targets(ctx, m, r, ord, rel, ceil, capMax)
}

// setHoldMax records the ceiling on a private copy of the row's meta.
func setHoldMax(r *Row, capMax string) {
	r.pkg.Meta = maps.Clone(r.pkg.Meta)
	if r.pkg.Meta == nil {
		r.pkg.Meta = map[string]string{}
	}
	r.pkg.Meta["hold_max"] = capMax
}

// gateDecided applies the hold ceiling and major gate to a verdict the manager judged itself; it
// reports true when the hold blocks the target.
func gateDecided(r *Row, ord ordering, rel *manager.Release, ceil, capMax string) bool {
	if !rel.Outdated {
		return false
	}
	if capMax != "" && rel.Target == r.Installed {
		addFlag(r, "held")
		return true
	}
	// A manager with no order of its own still has semver-shaped versions, except where they are
	// commit hashes.
	if _, ok := ord.Compare(r.Installed, r.Installed); !ok && r.Manager != "clone" && r.Manager != "flatpak" {
		ord = ordering{manager.Semver{}}
		ceil, _ = ord.Ceiling(r.Installed)
	}
	if c, ok := ord.Compare(rel.Target, capMax); capMax != "" && ok && c > 0 {
		addFlag(r, "held")
		return true
	}
	if c, ok := ord.Compare(rel.Target, ceil); ok && c > 0 {
		rel.Major = true
	}
	return false
}

// unorderable puts a row whose version pair cannot be ordered in info with an unknown version.
func unorderable(r *Row) error {
	r.Installed = cond(r.Installed == "", Unknown, r.Installed)
	r.Note = joinNote(r.Note, "version not orderable")
	addFlag(r, "unorderable")
	return nil
}

// ghosted reports whether a bin the manager lists is gone from disk.
func ghosted(r *Row) bool {
	for _, b := range r.Bins {
		if p := r.pkg.Paths[b]; p != "" {
			if _, err := os.Lstat(p); err != nil {
				return true
			}
		}
	}
	return false
}

// targets sets Target and MajorTarget from a registry answer, never downgrading and never crossing a hold.
func targets(ctx context.Context, m manager.Manager, r *Row, ord ordering, rel manager.Release, ceil, capMax string) error {
	if c, ok := ord.Compare(r.Installed, rel.Overall); ok && c > 0 {
		addFlag(r, "ahead")
		return nil
	}
	if c, ok := ord.Compare(rel.Target, r.Installed); ok && c > 0 {
		r.Target = rel.Target
	}
	major := rel.Overall
	if capMax != "" {
		if c, ok := ord.Compare(major, capMax); ok && c > 0 {
			hi, err := m.Latest(ctx, r.pkg, capMax)
			if err != nil {
				return err
			}
			major = hi.Target
		}
	}
	if c, ok := ord.Compare(major, ceil); ok && c > 0 {
		r.MajorTarget = major
	}
	if capMax != "" && r.Target == "" && r.MajorTarget == "" {
		if c, ok := ord.Compare(rel.Overall, r.Installed); ok && c > 0 {
			addFlag(r, "held")
		}
	}
	return nil
}

// ordering wraps a manager's Orderer so resolve holds a concrete type.
type ordering struct{ manager.Orderer }

func newOrdering(m manager.Manager) ordering {
	if o, ok := m.(manager.Orderer); ok {
		return ordering{o}
	}
	return ordering{manager.Semver{}}
}

func cond(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}

func joinNote(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}

func addFlag(r *Row, f string) {
	if !slices.Contains(r.Flags, f) {
		r.Flags = append(r.Flags, f)
	}
}

func hasInfoFlag(flags []string) bool {
	return slices.ContainsFunc(flags, func(f string) bool { return slices.Contains(infoFlags, f) })
}

// explanatoryOnly reports whether every info flag on the row only explains it, so an up-to-date row
// is current whatever its note says.
func explanatoryOnly(flags []string) bool {
	return slices.Contains(flags, "self") &&
		!slices.ContainsFunc(flags, func(f string) bool {
			return f != "self" && slices.Contains(infoFlags, f) || f == "held" || f == "ahead" || f == "unorderable"
		})
}

// bucket applies the precedence list: info flags, held skip, ahead, unorderable, held with no
// target, target, major target, else current.
func bucket(rep *Report, r Row) {
	info := hasInfoFlag(r.Flags) || slices.Contains(r.Flags, "ahead") || slices.Contains(r.Flags, "unorderable") ||
		slices.Contains(r.Flags, "held")
	switch {
	case info && (r.Note == "" || explanatoryOnly(r.Flags)) && r.Latest != "" && r.Latest == r.Installed:
		// A system or nightly row that is up to date has nothing to say.
		rep.Current = append(rep.Current, r)
	case info:
		rep.Info = append(rep.Info, r)
	case r.Target != "":
		rep.Actionable = append(rep.Actionable, r)
		if r.MajorTarget != "" {
			rep.Major = append(rep.Major, r)
		}
	case r.MajorTarget != "":
		rep.Major = append(rep.Major, r)
	default:
		rep.Current = append(rep.Current, r)
	}
}

// ExitCode is 1 when apply would change something, else 0.
func (r Report) ExitCode() int {
	if slices.ContainsFunc(r.Actionable, func(r Row) bool { return !r.Later }) {
		return 1
	}
	return 0
}
