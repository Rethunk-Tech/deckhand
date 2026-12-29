//go:build unix

package apply_test

import (
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
)

// A program being started holds copies of every open file until it execs, the lock's included.
func TestLockIsFreeOnceReleasedWhileProgramsStart(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	var starting sync.WaitGroup
	for range 4 {
		starting.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.CommandContext(t.Context(), "true").Run()
				}
			}
		})
	}
	defer starting.Wait()
	defer close(stop)
	path := filepath.Join(t.TempDir(), "apply.lock")
	for range 2000 {
		release, err := apply.Lock(path)
		if err != nil {
			t.Fatalf("lock after release: %v", err)
		}
		release()
	}
}
