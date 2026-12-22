// Package sh runs the host's CLIs.
package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Timeout bounds one command.
const Timeout = 2 * time.Minute

// waitDelay ends the wait for a child that outlives a command and holds its output pipe.
const waitDelay = 5 * time.Second

// Run runs name with args in dir (empty means the current one) with extra env and returns stdout.
// Stderr joins the error. A non-zero exit is an *exec.ExitError the caller may inspect with errors.As.
func Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: argv comes from the managers and the user's own tools config, never from fetched text
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = waitDelay
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Combined runs like Run but returns stdout and stderr together, for an Update's log.
func Combined(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: argv comes from the managers and the user's own tools config, never from fetched text
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = waitDelay
	out, err := cmd.CombinedOutput()
	// ErrWaitDelay means the command succeeded and left a child behind.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return string(out), fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}
