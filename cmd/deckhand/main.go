// Command deckhand reports, and holds back, updates for the host's developer tools.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/registry"
	"github.com/Rethunk-Tech/deckhand/internal/report"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// Exit codes: 0 nothing actionable, 1 apply would change something, 2 usage or no manager answered,
// 3 runtime error.
const (
	exitOK    = 0
	exitUsage = 2
	exitError = 3
)

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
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
	code, err := dispatch(ctx, args, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "deckhand: %v\n", err)
	}
	return code
}

func dispatch(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	if len(args) > 0 && args[0] == "hold" {
		return failure(runHold(args[1:]))
	}
	if len(args) > 0 && args[0] == "apply" {
		return exitUsage, usageError{"apply is not built yet"}
	}
	return runReport(ctx, args, stdout)
}

func failure(err error) (int, error) {
	var ue usageError
	switch {
	case err == nil:
		return exitOK, nil
	case errors.As(err, &ue):
		return exitUsage, err
	}
	return exitError, err
}

func runReport(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	var asJSON, all, listManagers bool
	var filters []string
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case a == "--all":
			all = true
		case a == "--managers":
			listManagers = true
		case strings.HasPrefix(a, "-"):
			return exitUsage, usageError{"unknown flag " + a}
		default:
			filters = append(filters, a)
		}
	}
	detected, skipped := registry.Split(registry.All())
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
	rep, err := report.Collect(ctx, report.Options{Managers: detected, Holds: holds, Now: time.Now(), Filters: filters})
	switch {
	case errors.Is(err, report.ErrNoTool), errors.Is(err, report.ErrNoManager):
		return exitUsage, err
	case err != nil:
		return exitError, err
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

// runHold implements `hold [MANAGER:]TOOL VERSION|--skip [--until DATE] [--reason TEXT]` and `hold --rm`.
func runHold(args []string) error {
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
			if strings.HasPrefix(a, "--") {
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
	f, err := hold.Load(path)
	if err != nil {
		return err
	}
	if rm {
		if !f.Remove(mgr, tool) {
			return usageError{"no hold for " + pos[0]}
		}
		return hold.Save(path, f)
	}
	h := hold.Hold{Tool: tool, Manager: mgr, Skip: skip, Reason: reason, Until: until}
	switch {
	case skip == (len(pos) == 2):
		return usageError{"hold needs exactly one of VERSION or --skip"}
	case len(pos) > 2:
		return usageError{"too many arguments"}
	case !skip && slices.Contains(registry.SkipOnlyHolds, mgr):
		return usageError{mgr + " takes --skip holds only"}
	case !skip:
		h.Max = pos[1]
	}
	if until != "" {
		if _, err := time.Parse("2006-01-02", until); err != nil {
			return usageError{"--until wants an ISO date (2006-01-02)"}
		}
	}
	f.Set(h)
	return hold.Save(path, f)
}
