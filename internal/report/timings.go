package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// slowest is how many lookups --timings names.
const slowest = 8

// timings records where a Collect spends its wall time; a nil *timings records nothing.
type timings struct {
	start  time.Time
	mu     sync.Mutex
	listed time.Duration
	inst   []span
	look   []span
}

type span struct {
	name string
	d    time.Duration
}

func newTimings(w io.Writer) *timings {
	if w == nil {
		return nil
	}
	return &timings{start: time.Now()}
}

// since adds the time from t0 to now under name: a lookup, else a manager's listing.
func (t *timings) since(lookup bool, name string, t0 time.Time) {
	if t == nil {
		return
	}
	d := time.Since(t0)
	t.mu.Lock()
	defer t.mu.Unlock()
	if lookup {
		t.look = append(t.look, span{name, d})
	} else {
		t.inst = append(t.inst, span{name, d})
	}
}

func (t *timings) markListed() {
	if t != nil {
		t.listed = time.Since(t.start)
	}
}

// write prints every manager's listing time, the slowest lookups, and the phase totals.
func (t *timings) write(w io.Writer) {
	if t == nil {
		return
	}
	byTime := func(a, b span) int { return cmp.Compare(b.d, a.d) }
	slices.SortFunc(t.inst, byTime)
	slices.SortFunc(t.look, byTime)
	for _, s := range t.inst {
		fmt.Fprintf(w, "installed %-10s %v\n", s.name, s.d.Round(time.Millisecond))
	}
	for _, s := range t.look[:min(slowest, len(t.look))] {
		fmt.Fprintf(w, "lookup    %s %v\n", s.name, s.d.Round(time.Millisecond))
	}
	fmt.Fprintf(w, "listed    %v (slowest manager)\ntotal     %v (%d lookups)\n",
		t.listed.Round(time.Millisecond), time.Since(t.start).Round(time.Millisecond), len(t.look))
}
