package sh_test

import (
	"context"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// A grandchild holding the pipe must not outlast the deadline by more than the wait delay.
func TestRunReturnsWhileAChildHoldsThePipe(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := sh.Run(ctx, "", nil, "sh", "-c", "sleep 600 & wait"); err == nil || time.Since(start) > 5*time.Minute {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
}

func TestCancelSendsSIGTERM(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	out, _ := sh.Combined(ctx, "", nil, "sh", "-c", `trap 'echo stopped; exit 1' TERM; while :; do sleep 0.1; done`)
	if out != "stopped\n" {
		t.Errorf("out = %q", out)
	}
}
