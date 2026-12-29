// Command deckhand reports, and holds back, updates for the host's developer tools.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/install"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/dnf"
	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
	"github.com/Rethunk-Tech/deckhand/internal/registry"
	"github.com/Rethunk-Tech/deckhand/internal/report"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// Exit codes: 0 nothing actionable, 1 apply would change something, 2 usage or no manager answered,
// 3 runtime error. apply: 1 an update failed or a named row was not applied, 4 another apply holds the lock.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
	exitError  = 3
	exitLocked = 4
)

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// usageTop is printed for --help, -h and `help` alone.
const usageTop = `usage: deckhand [--json] [--all] [--managers] [--timings] [--system] [[MANAGER:]TOOL...]
       deckhand hold [[MANAGER:]TOOL VERSION|--skip] [--until DATE] [--reason TEXT]
       deckhand hold --rm [MANAGER:]TOOL
       deckhand apply [--major] [--system] [--dry-run] [[MANAGER:]TOOL...]
       deckhand install [--dry-run] [--json] [--set SET]... [--list] [NAME...]
       deckhand --version | --help | -h | help

With no verb, deckhand reports which tools have a newer release (read-only). Filters name rows:
TOOL, or MANAGER:TOOL for one manager's row.
  --json      machine-readable report (actionable, major, info, current, managers, degraded)
  --all       also the current rows and the quiet info rows
  --system    only system package managers: dnf, AUR, snap, lpf and system flatpaks
  --managers  which managers were detected, and which were skipped
  --timings   where the run spent its time, on stderr

Each verb takes --help or -h for its own usage: deckhand hold|apply|install --help

Exit codes:
  0  nothing actionable (apply: everything done)
  1  an update is available (apply: a failure, or a named row was not applied)
  2  usage error, unknown tool, or no manager answered
  3  runtime error, a panic included
  4  another apply holds the lock (apply, install)
`

const usageHold = `usage: deckhand hold                                  list the holds
       deckhand hold [MANAGER:]TOOL VERSION [--until DATE] [--reason TEXT]
       deckhand hold [MANAGER:]TOOL --skip [--until DATE] [--reason TEXT]
       deckhand hold --rm [MANAGER:]TOOL

VERSION caps the tool there: it still updates up to it. --skip holds it with no cap (clone takes
--skip only). --until DATE (YYYY-MM-DD) ends the hold. A hold that names no current row is saved
with a warning.

Exit codes: 0 saved, removed or listed; 2 usage (unknown manager, VERSION that is not orderable,
no hold to remove); 3 runtime error.
`

const usageApply = `usage: deckhand apply [--major] [--system] [--dry-run] [[MANAGER:]TOOL...]

Updates the actionable rows one at a time under the apply lock, re-reading each version after its
update. With no TOOL named it first runs brew update, and ends with brew cleanup, flatpak uninstall
--unused, uv cache prune and npm cache verify.
An lpf row run from a terminal with DISPLAY opens lpf's licence and password dialogs.
  --major    also apply major-version updates
  --system   also upgrade system packages, first: one sudo dnf upgrade, the AUR helper (paru or yay),
             sudo snap refresh, then sudo for a refused system flatpak. Needs a terminal on stdin,
             else prints the command. A held package (version or --skip) is left out.
  --dry-run  list the steps and run none; takes no lock

Exit codes: 0 all done; 1 a failure, or a named row was not applied (dry run: something would
update, is refused or cannot be checked); 2 usage or no manager answered; 3 runtime error;
4 another apply holds the lock.
`

const usageInstall = `usage: deckhand install [--dry-run] [--json] [--set SET]... [NAME...]
       deckhand install --list [--json]

Installs what is missing, in user space; a present tool is never touched and nothing runs sudo.
With no NAME or --set: the [install.NAME] tools from tools.toml or tools.d. A NAME is one of those
or a built-in (--list shows them); your own table wins over a built-in.
  --set SET  every entry of a named set
  --list     each known entry, whether it is present, and how it would be installed
  --json     one JSON event per line (with --list, one object)
  --dry-run  list what is missing and install nothing; takes no lock

Exit codes: 0 nothing left missing; 1 something is (dry run included); 2 usage, unknown NAME or
SET, or nothing to install; 3 runtime error; 4 another apply holds the lock.
`

// verbUsage is each verb's usage, printed for `VERB --help` or `VERB -h` before the verb does anything.
var verbUsage = map[string]string{"hold": usageHold, "apply": usageApply, "install": usageInstall}

// Vars so a test can drive apply with fake managers and a fake terminal.
var (
	allManagers = registry.All
	newHost     = apply.NewHost
)

func isHelp(a string) bool { return a == "--help" || a == "-h" }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without the process exit, so a panic anywhere below exits 3, not Go's default 2.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(stderr, "deckhand: panic: %v\n", r)
			code = exitError
		}
	}()
	code, err := dispatch(ctx, args, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "deckhand: %v\n", err)
	}
	return code
}

func dispatch(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(stdout, versionLine())
		return exitOK, nil
	}
	if len(args) == 1 && (isHelp(args[0]) || args[0] == "help") {
		fmt.Fprint(stdout, usageTop)
		return exitOK, nil
	}
	if len(args) > 0 && slices.ContainsFunc(args[1:], isHelp) {
		if u, ok := verbUsage[args[0]]; ok {
			fmt.Fprint(stdout, u)
			return exitOK, nil
		}
	}
	if len(args) > 0 && args[0] == "hold" {
		return failure(runHold(ctx, args[1:], stdout, stderr))
	}
	if len(args) > 0 && args[0] == "apply" {
		return runApply(ctx, args[1:], stdout)
	}
	if len(args) > 0 && args[0] == "install" {
		return runInstall(ctx, args[1:], stdout)
	}
	return runReport(ctx, args, stdout)
}

// terminal is stdout when a person watches it, else nil.
func terminal(stdout io.Writer) *os.File {
	if stdout == io.Writer(os.Stdout) && term.IsTerminal(os.Stdout.Fd()) {
		return os.Stdout
	}
	return nil
}

// collect is report.Collect behind one redrawn line naming the managers not yet answered, since the
// report prints nothing until all have. With no terminal to redraw it on, there is no line.
func collect(ctx context.Context, live *os.File, o report.Options) (report.Report, error) {
	if live != nil && term.IsTerminal(os.Stderr.Fd()) {
		var drawn string
		o.Waiting = func(pending []string) {
			line := "checking for updates, waiting for: " + strings.Join(pending, " ")
			// A wrapped line cannot be redrawn.
			if width, _, err := term.GetSize(os.Stderr.Fd()); err == nil && width > 1 && len(line) >= width {
				line = line[:width-1]
			}
			// Each lookup counts in and out: only a new set of names is worth a redraw.
			if len(pending) > 0 && line != drawn {
				drawn = line
				fmt.Fprint(os.Stderr, "\r\x1b[K"+line)
			}
		}
		defer fmt.Fprint(os.Stderr, "\r\x1b[K")
	}
	return report.Collect(ctx, o)
}

func failure(err error) (int, error) {
	var ue usageError
	switch {
	case err == nil:
		return exitOK, nil
	case errors.As(err, &ue):
		return exitUsage, err
	case errors.Is(err, apply.ErrLocked):
		return exitLocked, err
	}
	return exitError, err
}

func runReport(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	var asJSON, all, listManagers, timed, system bool
	var filters []string
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case a == "--all":
			all = true
		case a == "--managers":
			listManagers = true
		case a == "--timings":
			timed = true
		case a == "--system":
			system = true
		case strings.HasPrefix(a, "-"):
			return exitUsage, usageError{"unknown flag " + a}
		default:
			filters = append(filters, a)
		}
	}
	ms := registry.All()
	if system {
		ms = registry.System(ms)
		aliasDNF(ms)
	}
	detected, skipped := registry.Split(ms)
	if listManagers {
		for _, m := range detected {
			fmt.Fprintf(stdout, "detected %s\n", m.ID())
		}
		for _, m := range skipped {
			fmt.Fprintf(stdout, "skipped  %s\n", m.ID())
		}
		return exitOK, nil
	}
	dir, err := tools.Dir()
	if err != nil {
		return exitError, err
	}
	if _, err := tools.Load(dir); err != nil {
		return exitError, err
	}
	hp, err := hold.Path()
	if err != nil {
		return exitError, err
	}
	holds, err := hold.Load(hp)
	if err != nil {
		return exitError, err
	}
	var live *os.File
	if !asJSON {
		live = terminal(stdout)
	}
	rep, err := collect(ctx, live, report.Options{Managers: detected, Holds: holds, Now: time.Now(), Filters: filters, Timings: timingsTo(timed)})
	switch {
	case errors.Is(err, report.ErrNoTool), errors.Is(err, report.ErrNoManager):
		return exitUsage, err
	case err != nil:
		return exitError, err
	}
	if system {
		dropUserFlatpaks(&rep)
	}
	if asJSON {
		err = report.WriteJSON(stdout, rep)
	} else {
		report.WriteText(stdout, rep, all)
	}
	if err != nil {
		return exitError, err
	}
	return rep.ExitCode(), nil
}

func aliasDNF(ms []manager.Manager) {
	for _, m := range ms {
		if d, ok := m.(*dnf.Manager); ok {
			d.Alias = true
		}
	}
}

func dropUserFlatpaks(rep *report.Report) {
	for _, rows := range []*[]report.Row{&rep.Actionable, &rep.Major, &rep.Info, &rep.Current} {
		*rows = slices.DeleteFunc(*rows, func(r report.Row) bool { return r.Manager == "flatpak" && !strings.HasPrefix(r.Tool, "system/") })
	}
}

// runSystem plans the system transactions and, unless dry, runs them. failed counts named rows not
// applied and, after a run, what it did not apply.
func runSystem(ctx context.Context, w io.Writer, byID map[string]manager.Manager, rep *report.Report, o apply.Options, ro report.Options, dry bool, host apply.Host) (txns []apply.Txn, failed int) {
	txns, failed = apply.PlanSystem(w, byID, rep, o)
	if dry || len(txns) == 0 {
		return txns, failed
	}
	n, ranDNF, moved := apply.RunSystem(ctx, w, byID, txns, host)
	failed += n
	// A dnf upgrade can bring new lpf recipes: rebuild their targets in this run.
	if ranDNF && byID["lpf"] != nil {
		ro.Filters = apply.FollowRecipes(ro.Filters, moved)
		if err := apply.Reread(ctx, rep, byID["lpf"], ro); err != nil {
			fmt.Fprintf(w, "FAIL lpf check: %v\n", err)
			failed++
		}
	}
	return txns, failed
}

// runHold implements `hold` (list), `hold [MANAGER:]TOOL VERSION|--skip [--until DATE]
// [--reason TEXT]` and `hold --rm`.
func runHold(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return listHolds(stdout)
	}
	var rm, skip bool
	var until, reason string
	var pos []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--rm":
			rm = true
		case "--skip":
			skip = true
		case "--until", "--reason":
			if i+1 >= len(args) {
				return usageError{a + " needs a value"}
			}
			i++
			if a == "--until" {
				until = args[i]
			} else {
				reason = args[i]
			}
		default:
			if strings.HasPrefix(a, "-") {
				return usageError{"unknown flag " + a}
			}
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		return usageError{"hold needs [MANAGER:]TOOL"}
	}
	mgr, tool, qualified := strings.Cut(pos[0], ":")
	if !qualified {
		mgr, tool = "", pos[0]
	} else if !registry.Known(mgr) && !slices.Contains(registry.SkipOnlyHolds, mgr) {
		return usageError{"no manager named " + mgr}
	}
	path, err := hold.Path()
	if err != nil {
		return err
	}
	if rm {
		return hold.Edit(path, func(f *hold.File) error {
			if !f.Remove(mgr, tool) {
				return usageError{"no hold for " + pos[0]}
			}
			return nil
		})
	}
	h := hold.Hold{Tool: tool, Manager: mgr, Skip: skip, Reason: reason, Until: until}
	var checked holdCheck
	switch {
	case skip == (len(pos) == 2):
		return usageError{"hold needs exactly one of VERSION or --skip"}
	case len(pos) > 2:
		return usageError{"too many arguments"}
	case !skip:
		var err error
		checked, err = checkVersionHold(ctx, mgr, tool, qualified, pos[1])
		if err != nil {
			return err
		}
		h.Max = pos[1]
	}
	if until != "" {
		if _, err := time.Parse("2006-01-02", until); err != nil {
			return usageError{"--until wants an ISO date (2006-01-02)"}
		}
	}
	if err := hold.Edit(path, func(f *hold.File) error { f.Set(h); return nil }); err != nil {
		return err
	}
	warnHold(ctx, stderr, pos[0], h.Max, checked)
	return nil
}

type holdCheck struct {
	rep     report.Report
	err     error
	checked bool
}

// checkVersionHold refuses a VERSION hold that could never apply.
func checkVersionHold(ctx context.Context, mgr, tool string, qualified bool, version string) (holdCheck, error) {
	switch {
	case slices.Contains(registry.SkipOnlyHolds, mgr):
		return holdCheck{}, usageError{mgr + " takes --skip holds only"}
	case !orderable(version):
		return holdCheck{}, usageError{"VERSION " + version + " is not a version: nothing could be ordered against it"}
	}
	if qualified {
		return holdCheck{}, nil
	}
	detected, _ := registry.Split(registry.All())
	rep, err := report.Collect(ctx, report.Options{Managers: detected, Now: time.Now(), Filters: []string{tool}})
	if err != nil && !errors.Is(err, report.ErrNoTool) {
		return holdCheck{}, err
	}
	return holdCheck{rep: rep, err: err, checked: true}, refuseUnqualifiedSkipOnly(rep)
}

// semverShaped reports whether a semver-ordered row can compare against v.
func semverShaped(v string) bool {
	v = brewRevisionRE.ReplaceAllString(v, "")
	_, ok := (manager.Semver{}).Compare(v, v)
	return ok
}

// warnHold warns when a saved hold names nothing installed (likely a typo), or caps a row that
// cannot be ordered against it (only uv rows order PEP 440).
func warnHold(ctx context.Context, stderr io.Writer, name, capMax string, checked holdCheck) {
	if !checked.checked {
		detected, _ := registry.Split(registry.All())
		checked.rep, checked.err = report.Collect(ctx, report.Options{Managers: detected, Now: time.Now(), Filters: []string{name}})
	}
	if errors.Is(checked.err, report.ErrNoTool) {
		fmt.Fprintf(stderr, "deckhand: warning: hold saved, but %s matches no current row (%v)\n", name, checked.err)
		return
	}
	if checked.err != nil || capMax == "" || semverShaped(capMax) {
		return
	}
	for _, rows := range [][]report.Row{checked.rep.Actionable, checked.rep.Major, checked.rep.Info, checked.rep.Current} {
		for _, r := range rows {
			if r.Manager != "uv" {
				fmt.Fprintf(stderr, "deckhand: warning: hold saved, but %s cannot be ordered against %s, so it caps nothing there\n", r.Key, capMax)
				return
			}
		}
	}
}

func listHolds(stdout io.Writer) error {
	path, err := hold.Path()
	if err != nil {
		return err
	}
	f, err := hold.Load(path)
	if err != nil {
		return err
	}
	for _, h := range f.Holds {
		line := h.Tool
		if h.Manager != "" {
			line = h.Manager + ":" + h.Tool
		}
		if h.Skip {
			line += " --skip"
		} else {
			line += " " + h.Max
		}
		if h.Until != "" {
			line += " until " + h.Until
			if h.Expired(time.Now()) {
				line += " (expired)"
			}
		}
		if h.Reason != "" {
			line += ": " + h.Reason
		}
		fmt.Fprintln(stdout, line)
	}
	return nil
}

var brewRevisionRE = regexp.MustCompile(`_\d+$`)

// orderable reports whether v is a version some manager can order: semver (with a brew `_N`
// revision) or PEP 440.
func orderable(v string) bool {
	if semverShaped(v) {
		return true
	}
	_, ok := uv.New().Compare(v, v)
	return ok
}

func refuseUnqualifiedSkipOnly(rep report.Report) error {
	owner := skipOnlyIn(rep)
	if owner != "" {
		return usageError{owner + " takes --skip holds only"}
	}
	return nil
}

func skipOnlyIn(rep report.Report) string {
	for _, rows := range [][]report.Row{rep.Actionable, rep.Major, rep.Info, rep.Current} {
		for _, r := range rows {
			if slices.Contains(registry.SkipOnlyHolds, r.Manager) {
				return r.Manager
			}
		}
	}
	return ""
}

// runApply implements `apply [--major] [--system] [--dry-run] [[MANAGER:]TOOL...]`.
func runApply(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	var o apply.Options
	var filters []string
	var dry, system bool
	for _, a := range args {
		switch {
		case a == "--dry-run":
			dry = true
		case a == "--system":
			system = true
		case a == "--major":
			o.Major = true
		case strings.HasPrefix(a, "-"):
			return exitUsage, usageError{"unknown flag " + a}
		default:
			filters = append(filters, a)
		}
	}
	o.Named = len(filters) > 0
	home, err := os.UserHomeDir()
	if err != nil {
		return exitError, fmt.Errorf("home dir: %w", err)
	}
	if !dry {
		release, err := apply.Lock(filepath.Join(home, ".cache", "deckhand", "apply.lock"))
		if err != nil {
			return failure(err)
		}
		defer release()
	}
	hp, err := hold.Path()
	if err != nil {
		return exitError, err
	}
	holds, err := hold.Load(hp)
	if err != nil {
		return exitError, err
	}
	o.Holds = holds
	o.Live = terminal(stdout)
	detected, _ := registry.Split(allManagers())
	if system {
		aliasDNF(detected)
	}
	if !dry {
		if err := apply.Prepare(ctx, detected); err != nil {
			return exitError, err
		}
	}
	tally := &apply.Tally{W: stdout}
	stdout = tally
	var stale int
	if !dry {
		stale = apply.Refresh(ctx, stdout, detected, o)
	}
	opts := report.Options{Managers: detected, Holds: holds, Now: time.Now(), Filters: filters, Major: o.Major}
	rep, err := collect(ctx, o.Live, opts)
	switch {
	case errors.Is(err, report.ErrNoTool), errors.Is(err, report.ErrNoManager):
		return exitUsage, err
	case err != nil:
		return exitError, err
	}
	byID := map[string]manager.Manager{}
	for _, m := range detected {
		byID[m.ID()] = m
	}
	host := newHost()
	var txns []apply.Txn
	var failed int
	if system {
		txns, failed = runSystem(ctx, stdout, byID, &rep, o, opts, dry, host)
	}
	plan := apply.Select(rep, o)
	var flatpaks []apply.Item
	if system {
		flatpaks = apply.TakeSystemFlatpaks(&plan)
	}
	for _, r := range plan.NeedMajor {
		fmt.Fprintf(stdout, "needs --major: %s %s -> %s\n", r.Key, r.Installed, r.MajorTarget)
	}
	for _, rf := range plan.Refused {
		fmt.Fprintf(stdout, "%s: %s\n", rf.Row.Key, rf.Reason)
	}
	unchecked := apply.Unchecked(stdout, rep, o)
	if dry {
		apply.PreviewSystem(stdout, txns, flatpaks)
		apply.Preview(stdout, detected, plan, o)
		if len(txns)+len(flatpaks)+failed+len(plan.Todo)+len(plan.Refused) > 0 || unchecked > 0 {
			return exitFailed, nil
		}
		return exitOK, nil
	}
	failed += stale + unchecked + apply.Run(ctx, stdout, byID, rep, plan, o)
	failed += apply.RunSystemFlatpaks(sh.Live(ctx, o.Live), stdout, byID["flatpak"], flatpaks, host)
	failed += apply.Finish(ctx, stdout, detected, rep, o)
	tally.Summary()
	if failed > 0 || len(plan.Refused) > 0 {
		return exitFailed, nil
	}
	return exitOK, nil
}

func installArgs(args []string) (o install.Options, list bool, sets, names []string, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--dry-run":
			o.DryRun = true
		case a == "--json":
			o.JSON = true
		case a == "--set":
			if i+1 >= len(args) {
				return o, list, nil, nil, usageError{a + " needs a value"}
			}
			i++
			sets = append(sets, args[i])
		case a == "--list":
			list = true
		case strings.HasPrefix(a, "-"):
			return o, list, nil, nil, usageError{"unknown flag " + a}
		default:
			names = append(names, a)
		}
	}
	return o, list, sets, names, nil
}

// runInstall implements `install [--dry-run] [--json] [--set SET]... [NAME...]` and `install --list [--json]`.
func runInstall(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	o, list, sets, names, err := installArgs(args)
	if err != nil {
		return exitUsage, err
	}
	if list && (o.DryRun || len(names)+len(sets) > 0) {
		return exitUsage, usageError{"install --list takes only --json"}
	}
	dir, err := tools.Dir()
	if err != nil {
		return exitError, err
	}
	own, err := tools.LoadInstalls(dir)
	if err != nil {
		return exitError, err
	}
	o.Home, err = os.UserHomeDir()
	if err != nil {
		return exitError, fmt.Errorf("home dir: %w", err)
	}
	all, names, err := installEntries(own, sets, names)
	if err != nil {
		if _, ok := errors.AsType[usageError](err); ok {
			return exitUsage, err
		}
		return exitError, err
	}
	if list {
		if err := install.List(ctx, stdout, all, o); err != nil {
			return exitError, err
		}
		return exitOK, nil
	}
	want := own
	if len(names) > 0 {
		want = map[string]tools.Install{}
		for _, n := range names {
			t, ok := all[n]
			if !ok {
				return exitUsage, usageError{n + " is neither built in nor an [install." + n + "] table (deckhand install --list)"}
			}
			want[n] = t
		}
	}
	if len(want) == 0 {
		return exitUsage, usageError{"no [install.NAME] table in " + dir + "/tools.toml or tools.d; name a built-in (deckhand install --list)"}
	}
	hp, err := hold.Path()
	if err != nil {
		return exitError, err
	}
	o.Holds, err = hold.Load(hp)
	if err != nil {
		return exitError, err
	}
	if !o.DryRun {
		release, err := apply.Lock(filepath.Join(o.Home, ".cache", "deckhand", "apply.lock"))
		if err != nil {
			return failure(err)
		}
		defer release()
	}
	o.Terminal = slices.Contains(sets, "terminal")
	if !o.JSON {
		o.Live = terminal(stdout)
	}
	if install.Run(ctx, stdout, want, o) > 0 {
		return exitFailed, nil
	}
	return exitOK, nil
}

// installEntries is every entry that can be named, the user's over the built-ins, and the names
// with each set's appended.
func installEntries(own map[string]tools.Install, sets, names []string) (map[string]tools.Install, []string, error) {
	all, known, err := tools.Known()
	if err != nil {
		return nil, nil, err
	}
	for _, set := range sets {
		if len(known[set]) == 0 {
			return nil, nil, usageError{"no set named " + set + ", or it is empty"}
		}
		names = append(names, known[set]...)
	}
	maps.Copy(all, own)
	return all, names, nil
}

// versionLine is "deckhand VERSION (SHA)" from the build's embedded VCS data; `go install` of a release embeds no SHA.
func versionLine() string {
	version, sha := "devel", ""
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			version = v
		}
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				sha = " (" + s.Value[:7] + ")"
			}
		}
	}
	return "deckhand " + version + sha
}

// timingsTo sends --timings to stderr, so --json on stdout stays parseable.
func timingsTo(on bool) io.Writer {
	if on {
		return os.Stderr
	}
	return nil
}
