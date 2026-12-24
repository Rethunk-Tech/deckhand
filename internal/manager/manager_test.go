package manager_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

func TestCeilingFollowsCargosMajorRule(t *testing.T) {
	t.Parallel()
	for cur, want := range map[string]string{"1.2.3": "1.999999.999999", "0.17.8": "0.17.999999", "0.0.4": "0.0.4"} {
		got, ok := manager.Semver{}.Ceiling(cur)
		if !ok || got != want {
			t.Errorf("Ceiling(%s) = %q, %v; want %q", cur, got, ok, want)
		}
	}
	if _, ok := (manager.Semver{}).Ceiling("(devel)"); ok {
		t.Error("an unparseable version has no ceiling")
	}
}

func TestPickSplitsTargetFromOverall(t *testing.T) {
	t.Parallel()
	got := manager.Pick(manager.Semver{}, []string{"0.17.0", "0.17.9", "0.18.1", "junk"}, "0.17.999999")
	if got.Target != "0.17.9" || got.Overall != "0.18.1" {
		t.Errorf("Pick = %+v", got)
	}
	got = manager.Pick(manager.Semver{}, []string{"junk", "1.0.0"}, "")
	if got.Target != "1.0.0" || got.Overall != "1.0.0" {
		t.Errorf("Pick with unorderable first version = %+v", got)
	}
}

func TestPseudoVersionIsNotAPrerelease(t *testing.T) {
	t.Parallel()
	if manager.IsPrerelease("v0.12.1-0.20260101000000-0123456789ab") {
		t.Error("pseudo-version counted as prerelease")
	}
	if !manager.IsPrerelease("v1.0.0-rc.1") {
		t.Error("rc is a prerelease")
	}
}

// Two keys fetch at once (each fetch waits for the other to start); one key fetches once.
func TestCacheFetchesKeysConcurrentlyAndEachOnce(t *testing.T) {
	t.Parallel()
	var c manager.Cache
	var started sync.WaitGroup
	started.Add(2)
	var calls atomic.Int32
	var wg sync.WaitGroup
	for _, k := range []string{"a", "b", "a", "b"} {
		wg.Go(func() {
			_, _ = c.Get(k, func() ([]string, error) {
				calls.Add(1)
				started.Done()
				started.Wait()
				return []string{k}, nil
			})
		})
	}
	wg.Wait()
	if calls.Load() != 2 {
		t.Errorf("fetches = %d", calls.Load())
	}
}
