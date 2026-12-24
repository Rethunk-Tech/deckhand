// Package hold reads and writes ~/.config/deckhand/holds.toml.
package hold

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	safefs "github.com/Rethunk-Tech/go-safefs"
	"github.com/pelletier/go-toml/v2"
)

const dateLayout = "2006-01-02"

// Hold pins or skips one tool.
type Hold struct {
	Tool    string `toml:"tool"`
	Manager string `toml:"manager,omitempty"`
	Max     string `toml:"max,omitempty"`
	Skip    bool   `toml:"skip,omitempty"`
	Reason  string `toml:"reason,omitempty"`
	Until   string `toml:"until,omitempty"`
}

// File is the whole hold file.
type File struct {
	Holds []Hold `toml:"hold"`
}

// Path is the hold file location.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config dir: %w", err)
	}
	return filepath.Join(dir, "deckhand", "holds.toml"), nil
}

// Load reads path; a missing file is an empty one.
func Load(path string) (File, error) {
	var f File
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("read %s: %w", path, err)
	}
	dec := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, h := range f.Holds {
		if h.Until != "" {
			if _, err := time.Parse(dateLayout, h.Until); err != nil {
				return File{}, fmt.Errorf("parse %s: invalid until for %s: %w", path, h.Tool, err)
			}
		}
	}
	return f, nil
}

// Save writes path atomically.
func Save(path string, f File) error {
	data, err := toml.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode holds: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if err := safefs.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// Expired reports whether the hold's until date has passed at now.
func (h Hold) Expired(now time.Time) bool {
	if h.Until == "" {
		return false
	}
	t, err := time.ParseInLocation(dateLayout, h.Until, now.Location())
	return err == nil && !now.Before(t.AddDate(0, 0, 1))
}

// Edit applies change to the holds at path under a lock, so a concurrent edit is not lost.
func Edit(path string, change func(*File) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	release, err := lock(path + ".lock")
	if err != nil {
		return err
	}
	defer release()
	f, err := Load(path)
	if err != nil {
		return err
	}
	if err := change(&f); err != nil {
		return err
	}
	return Save(path, f)
}

// Find returns the hold for a tool: one live at now wins over an expired one, then an exact manager
// match over a manager-less one. An expired hold is returned only when nothing live matches.
func (f *File) Find(now time.Time, manager, tool string, aliases ...string) (Hold, bool) {
	rank := func(h Hold) int {
		r := 0
		if !h.Expired(now) {
			r = 2
		}
		if h.Manager != "" {
			r++
		}
		return r
	}
	var best Hold
	found := false
	for _, h := range f.Holds {
		if h.Tool != tool && !slices.Contains(aliases, h.Tool) {
			continue
		}
		if h.Manager != "" && h.Manager != manager {
			continue
		}
		if !found || rank(h) > rank(best) {
			best, found = h, true
		}
	}
	return best, found
}

// Set adds or replaces the hold for the same tool and manager.
func (f *File) Set(h Hold) {
	for i, o := range f.Holds {
		if o.Tool == h.Tool && o.Manager == h.Manager {
			f.Holds[i] = h
			return
		}
	}
	f.Holds = append(f.Holds, h)
}

// Remove drops the hold for the tool and manager, reporting whether one existed.
func (f *File) Remove(manager, tool string) bool {
	n := len(f.Holds)
	f.Holds = slices.DeleteFunc(f.Holds, func(h Hold) bool { return h.Tool == tool && h.Manager == manager })
	return len(f.Holds) != n
}
