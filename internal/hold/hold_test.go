package hold_test

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
)

func TestRoundTripFindAndExpiry(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "d", "holds.toml")
	var f hold.File
	f.Set(hold.Hold{Tool: "ruff", Max: "0.17.8", Until: "2026-01-01"})
	f.Set(hold.Hold{Tool: "ruff", Manager: "uv", Skip: true})
	f.Set(hold.Hold{Tool: "ruff", Max: "0.17.9"}) // Replaces the manager-less hold.
	if err := hold.Save(path, f); err != nil {
		t.Fatal(err)
	}
	got, err := hold.Load(path)
	if err != nil || len(got.Holds) != 2 {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	if h, _ := got.Find(time.Now(), "uv", "ruff"); !h.Skip {
		t.Error("the manager-qualified hold wins")
	}
	if h, _ := got.Find(time.Now(), "bun", "ruff"); h.Max != "0.17.9" {
		t.Errorf("manager-less hold = %+v", h)
	}
	if !(hold.Hold{Until: "2026-01-01"}).Expired(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Error("a past until is expired")
	}
	if !got.Remove("uv", "ruff") || got.Remove("uv", "ruff") {
		t.Error("Remove reports whether a hold existed")
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	t.Parallel()
	if f, err := hold.Load(filepath.Join(t.TempDir(), "none.toml")); err != nil || len(f.Holds) != 0 {
		t.Errorf("missing file: %+v, %v", f, err)
	}
}

func TestUntilLocalDayAndInvalidDate(t *testing.T) {
	loc := time.FixedZone("local", -7*60*60)
	h := hold.Hold{Until: "2027-03-01"}
	if h.Expired(time.Date(2027, 3, 1, 18, 0, 0, 0, loc)) ||
		!h.Expired(time.Date(2027, 3, 2, 0, 0, 0, 0, loc)) {
		t.Error("hold must expire at the end of the local date")
	}
	path := filepath.Join(t.TempDir(), "holds.toml")
	if err := os.WriteFile(path, []byte("[[hold]]\ntool = 'x'\nuntil = 'not-a-date'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Load(path); err == nil {
		t.Error("invalid until date accepted")
	}
}

func TestALiveHoldBeatsAnExpiredOne(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	f := hold.File{Holds: []hold.Hold{{Manager: "uv", Tool: "ruff", Max: "1.0", Until: "2020-01-01"}, {Tool: "ruff", Skip: true}}}
	if h, ok := f.Find(now, "uv", "ruff"); !ok || !h.Skip {
		t.Errorf("Find = %+v, want the live skip", h)
	}
	f.Holds = f.Holds[:1]
	if h, ok := f.Find(now, "uv", "ruff"); !ok || !h.Expired(now) {
		t.Errorf("Find = %+v, %v: an expired hold alone is still reported", h, ok)
	}
}

func TestConcurrentEditsKeepEveryHold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "holds.toml")
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := hold.Edit(path, func(f *hold.File) error {
				f.Set(hold.Hold{Tool: strconv.Itoa(i), Skip: true})
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f, err := hold.Load(path); err != nil || len(f.Holds) != 20 {
		t.Errorf("%d holds, %v; want 20", len(f.Holds), err)
	}
}

func FuzzLoad(f *testing.F) {
	for _, seed := range []string{
		"[[hold]]\ntool = \"ruff\"\nmax = \"0.17.8\"\nuntil = \"2026-01-01\"\n",
		"[[hold]]\ntool = \"x\"\nskip = true\nmanager = \"uv\"\n",
		"", "[[hold]", "unknown = 1\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		path := filepath.Join(t.TempDir(), "holds.toml")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := hold.Load(path)
		if err != nil {
			return
		}
		got.Find(time.Now(), "uv", "ruff")
		if err := hold.Save(filepath.Join(t.TempDir(), "out.toml"), got); err != nil {
			t.Fatal(err)
		}
	})
}
