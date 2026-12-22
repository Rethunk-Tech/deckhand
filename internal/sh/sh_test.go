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
