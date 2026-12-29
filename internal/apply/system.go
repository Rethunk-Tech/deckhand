package apply

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
)

// Host is the terminal the system commands ask on.
type Host struct {
	// Terminal reports whether stdin is a terminal someone can answer on.
	Terminal func() bool
	Exec     func(ctx context.Context, argv []string) error
}

// NewHost passes stdio through with no capture or timeout.
func NewHost() Host {
	return Host{
		Terminal: func() bool { return term.IsTerminal(os.Stdin.Fd()) },
		Exec: func(ctx context.Context, argv []string) error {
			// Never killed: Ctrl-C reaches the child from the terminal, and it winds down itself.
			cmd := exec.CommandContext(context.WithoutCancel(ctx), argv[0], argv[1:]...) //nolint:gosec // G204: fixed commands over installed package names and the user's holds
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			if term.IsTerminal(os.Stdout.Fd()) {
				fmt.Println("$", strings.Join(argv, " "))
			}
			return cmd.Run()
		},
	}
}

var errNoTerminal = errors.New("no terminal on stdin")

func (h Host) run(ctx context.Context, argv []string) error {
	if !h.Terminal() {
		return fmt.Errorf("%w, run: %s", errNoTerminal, strings.Join(argv, " "))
	}
	return h.Exec(ctx, argv)
}

// Txn is one manager's upgrade command and the rows it should move.
type Txn struct {
	ID   string
	Argv []string
	Rows []report.Row
	Err  error
}

// systemOrder is the order transactions run in.
var systemOrder = []string{"dnf", "aur", "snap"}

// PlanSystem moves the Transactor rows out of rep, so Select never sees them, and returns one
// transaction per manager with a pending, unheld row, plus how many named rows are not applied.
func PlanSystem(w io.Writer, byID map[string]manager.Manager, rep *report.Report, o Options) (txns []Txn, refused int) {
	now := time.Now()
	rows := map[string][]report.Row{}
	skipped := map[string][]string{}
	rep.Info = slices.DeleteFunc(rep.Info, func(r report.Row) bool {
		if _, ok := byID[r.Manager].(manager.Transactor); !ok {
			return false
		}
		p := r.Pkg()
		h, held := o.Holds.Find(now, r.Manager, r.Tool, p.Meta["alias"])
		switch {
		case held && !h.Expired(now):
			skipped[r.Manager] = append(skipped[r.Manager], r.Tool)
			fmt.Fprintf(w, "%s: held, left out\n", r.Key)
		case p.Meta["next"] != "":
			rows[r.Manager] = append(rows[r.Manager], r)
			return true
		case o.Named:
			fmt.Fprintf(w, "%s: %s\n", r.Key, reason(r))
		default:
			return true
		}
		if o.Named {
			refused++
		}
		return true
	})
	// A current snap's hold must still stop a bare refresh, which could find a newer one by then.
	for _, r := range rep.Current {
		if h, ok := o.Holds.Find(now, r.Manager, r.Tool); r.Manager == "snap" && ok && !h.Expired(now) {
			skipped[r.Manager] = append(skipped[r.Manager], r.Tool)
		}
	}
	for _, id := range systemOrder {
		if len(rows[id]) == 0 {
			continue
		}
		var pending []string
		for _, r := range rows[id] {
			pending = append(pending, r.Tool)
		}
		// dnf and the AUR helper resolve afresh, so they get every live hold; snap is told names,
		// so only a held pending snap matters.
		held := skipped[id]
		if id != "snap" {
			for _, h := range o.Holds.Holds {
				if (h.Manager == "" || h.Manager == id) && !h.Expired(now) && !strings.HasPrefix(h.Tool, "-") {
					held = append(held, h.Tool)
				}
			}
			slices.Sort(held)
			held = slices.Compact(held)
		}
		t, ok := byID[id].(manager.Transactor)
		if !ok {
			continue
		}
		argv, err := t.Transaction(pending, held, !o.Named)
		txns = append(txns, Txn{ID: id, Argv: argv, Rows: rows[id], Err: err})
	}
	return txns, refused
}

// RunSystem runs each transaction and decides what was applied by re-reading versions, so a
// declined prompt is a failure whatever the command exits with. ranDNF reports that dnf ran, moved
// the packages it changed.
func RunSystem(ctx context.Context, w io.Writer, byID map[string]manager.Manager, txns []Txn, h Host) (failed int, ranDNF bool, moved []string) {
	for _, t := range txns {
		if ctx.Err() != nil {
			fmt.Fprintln(w, "interrupted")
			return failed + 1, ranDNF, moved
		}
		if t.Err != nil {
			fmt.Fprintf(w, "FAIL %s: %v\n", t.ID, t.Err)
			failed++
			continue
		}
		v, ok := byID[t.ID].(manager.Versioner)
		if !ok {
			fmt.Fprintf(w, "FAIL %s: cannot re-read versions\n", t.ID)
			failed++
			continue
		}
		before := make([]string, len(t.Rows))
		for i, r := range t.Rows {
			if before[i], _ = v.InstalledVersion(ctx, r.Tool); before[i] == "" {
				before[i] = r.Installed
			}
		}
		err := h.run(ctx, t.Argv)
		if errors.Is(err, errNoTerminal) {
			fmt.Fprintf(w, "FAIL %s: %v\n", t.ID, err)
			failed++
			continue
		}
		ranDNF = ranDNF || t.ID == "dnf"
		if err != nil {
			fmt.Fprintf(w, "FAIL %s: %s: %v\n", t.ID, strings.Join(t.Argv, " "), err)
			failed++
		}
		for i, r := range t.Rows {
			after, err := v.InstalledVersion(context.WithoutCancel(ctx), r.Tool)
			switch {
			case err != nil:
				fmt.Fprintf(w, "FAIL %s: re-read installed: %v\n", r.Key, err)
				failed++
			case after == before[i]:
				fmt.Fprintf(w, "FAIL %s: not applied: still %s\n", r.Key, after)
				failed++
			default:
				fmt.Fprintf(w, "ok   %s %s -> %s\n", r.Key, before[i], after)
				if t.ID == "dnf" {
					moved = append(moved, r.Tool)
				}
			}
		}
	}
	return failed, ranDNF, moved
}

// FollowRecipes widens a named run's filters to the lpf target of each upgraded lpf-* recipe: the
// recipe only builds that target, which stays old until lpf rebuilds it.
func FollowRecipes(filters, moved []string) []string {
	if len(filters) == 0 {
		return filters // empty already means every row
	}
	out := slices.Clone(filters)
	for _, name := range moved {
		if target, ok := strings.CutPrefix(strings.TrimSuffix(name, ".noarch"), "lpf-"); ok {
			out = append(out, "lpf:"+target)
		}
	}
	return out
}

// Reread replaces m's rows in rep with what it lists now, under the same filters.
func Reread(ctx context.Context, rep *report.Report, m manager.Manager, o report.Options) error {
	filters := o.Filters
	o.Managers, o.Filters = []manager.Manager{m}, nil
	fresh, err := report.Collect(ctx, o)
	if err != nil {
		return err
	}
	for _, p := range []struct{ old, now *[]report.Row }{
		{&rep.Actionable, &fresh.Actionable}, {&rep.Info, &fresh.Info}, {&rep.Current, &fresh.Current},
	} {
		*p.old = slices.DeleteFunc(*p.old, func(r report.Row) bool { return r.Manager == m.ID() })
		for _, r := range *p.now {
			if report.Named(r, filters) {
				*p.old = append(*p.old, r)
			}
		}
	}
	return nil
}

// TakeSystemFlatpaks moves the system-installation flatpaks out of the plan.
func TakeSystemFlatpaks(p *Plan) (out []Item) {
	p.Todo = slices.DeleteFunc(p.Todo, func(it Item) bool {
		sys := it.Row.Manager == "flatpak" && it.Row.Pkg().Meta["installation"] == "system"
		if sys {
			out = append(out, it)
		}
		return sys
	})
	return out
}

func flatpakArgv(items []Item) []string {
	argv := []string{"sudo", "flatpak", "update", "--system", "-y"}
	for _, it := range items {
		argv = append(argv, it.Row.Pkg().Meta["ref"])
	}
	return argv
}

// RunSystemFlatpaks tries each as the user, then updates the refused ones in one sudo command.
func RunSystemFlatpaks(ctx context.Context, w io.Writer, m manager.Manager, items []Item, h Host) (failed int) {
	var refused []Item
	done := func(it Item) {
		after, err := verify(ctx, m, it)
		if err != nil {
			fmt.Fprintf(w, "FAIL %s: %v\n", it.Row.Key, err)
			failed++
			return
		}
		fmt.Fprintf(w, "ok   %s %s -> %s\n", it.Row.Key, it.Row.Installed, after)
	}
	for _, it := range items {
		if _, err := m.Update(ctx, it.Row.Pkg(), it.Target); err != nil {
			refused = append(refused, it)
			continue
		}
		done(it)
	}
	if len(refused) == 0 || ctx.Err() != nil {
		return failed + len(refused)
	}
	if err := h.run(ctx, flatpakArgv(refused)); err != nil {
		fmt.Fprintf(w, "FAIL flatpak: %v\n", err)
		if errors.Is(err, errNoTerminal) {
			return failed + 1
		}
	}
	for _, it := range refused {
		done(it)
	}
	return failed
}

// PreviewSystem prints the system commands without running any.
func PreviewSystem(w io.Writer, txns []Txn, flatpaks []Item) {
	for _, t := range txns {
		for _, r := range t.Rows {
			fmt.Fprintf(w, "would update %s %s -> %s\n", r.Key, r.Installed, r.Pkg().Meta["next"])
		}
		if t.Err != nil {
			fmt.Fprintf(w, "%s: %v\n", t.ID, t.Err)
			continue
		}
		fmt.Fprintf(w, "would run: %s\n", strings.Join(t.Argv, " "))
	}
	for _, it := range flatpaks {
		fmt.Fprintf(w, "would update %s %s -> %s\n", it.Row.Key, it.Row.Installed, it.Target)
	}
	if len(flatpaks) > 0 {
		fmt.Fprintf(w, "would run, for any the user-level update is refused: %s\n", strings.Join(flatpakArgv(flatpaks), " "))
	}
}
