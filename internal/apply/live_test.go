//go:build unix

package apply_test

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/report"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

type gatedMgr struct {
	updatedMgr
	gate string
}

func (m gatedMgr) Update(ctx context.Context, _ manager.Pkg, _ string) (string, error) {
	return sh.Combined(ctx, "", nil, "sh", "-c", `echo early; until [ -e "$0" ]; do sleep 0.02; done`, m.gate)
}

func TestRunShowsAnUpdateBeforeItEnds(t *testing.T) {
	t.Parallel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	if err := r.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), "gate")
	m := gatedMgr{updatedMgr{pkgs: []manager.Pkg{{Name: "x", Version: "2"}}}, gate}
	plan := apply.Plan{Todo: []apply.Item{{Row: row("a", "x", "1", "2", "")}}}
	var out bytes.Buffer
	done := make(chan int)
	// Cancelled on the way out, so a failed read does not leave the command waiting.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		done <- apply.Run(ctx, &out, map[string]manager.Manager{"a": m}, report.Report{}, plan, apply.Options{Live: w})
	}()
	lines := bufio.NewScanner(r)
	var seen []string
	for lines.Scan() && lines.Text() != "early" {
		seen = append(seen, lines.Text())
	}
	if lines.Text() != "early" {
		t.Fatalf("no output while the command ran: %v", lines.Err())
	}
	if len(seen) != 1 || !strings.HasPrefix(seen[0], "$ sh -c ") {
		t.Errorf("before the output: %q", seen)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if failed := <-done; failed != 0 || !strings.HasPrefix(out.String(), "updating a:x from 1\n") {
		t.Errorf("failed %d: %s", failed, out.String())
	}
}
