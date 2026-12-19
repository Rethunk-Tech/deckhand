// Package appimage reports and updates AppImages through GearLever.
package appimage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

const app = "it.mijorus.gearlever"

// Manager is the GearLever manager.
type Manager struct {
	manager.Judge
	roots []string
}

// New returns the manager.
func New() *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{roots: []string{
		filepath.Join(h, ".local", "share", "flatpak", "app", app), filepath.Join("/var/lib/flatpak/app", app),
	}}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "appimage" }

// Detect reports whether GearLever's flatpak is installed.
func (m *Manager) Detect() bool {
	for _, r := range m.roots {
		if _, err := os.Stat(r); err == nil {
			return true
		}
	}
	return false
}

// Prefixes lists no tree: an AppImage is one file, claimed by path.
func (*Manager) Prefixes() []string { return nil }

var (
	listRE   = regexp.MustCompile(`^(.*?)\s+\[([^\]]*)\]\s+\[([^\]]*)\]\s+(/.*?)\s*$`)
	updateRE = regexp.MustCompile(`\s(/\S.*?)\s*$`)
	commitRE = regexp.MustCompile(` \([0-9a-f]{4,}\)$`)
)

// Installed parses `--list-installed` and marks the entries `--list-updates` names.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "flatpak", "run", app, "--list-installed")
	if err != nil {
		return nil, fmt.Errorf("gearlever --list-installed: %w", err)
	}
	ups, err := sh.Run(ctx, "", nil, "flatpak", "run", app, "--list-updates")
	if err != nil {
		return nil, fmt.Errorf("gearlever --list-updates: %w", err)
	}
	return Parse(out, ups), nil
}

// Parse keys each row by its path, since GearLever renames an entry on update (the name rides in
// Note). It reads rows by their bracketed fields and trailing path, since names carry spaces,
// parentheses and non-ASCII.
func Parse(installed, updates string) []manager.Pkg {
	pending := map[string]bool{}
	for line := range strings.Lines(updates) {
		if m := updateRE.FindStringSubmatch(strings.TrimRight(line, "\n")); m != nil && strings.Contains(line, "Update available") {
			pending[m[1]] = true
		}
	}
	var pkgs []manager.Pkg
	for line := range strings.Lines(installed) {
		m := listRE.FindStringSubmatch(strings.TrimRight(line, "\n"))
		if m == nil {
			continue
		}
		ver := m[2]
		if ver == "Not specified" {
			ver = ""
		}
		base := filepath.Base(m[4])
		p := manager.Pkg{
			Name: m[4], Note: commitRE.ReplaceAllString(m[1], ""), Version: ver, Bins: []string{base},
			Paths: map[string]string{base: m[4]}, Meta: map[string]string{"path": m[4]},
		}
		if strings.Contains(m[3], "UpdatesNotAvailable") {
			p.Flags = append(p.Flags, "untracked")
			p.Note += ": GearLever has no update source"
		}
		if pending[m[4]] {
			p.Meta["pending"] = "1"
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// Latest knows only that an update is available: the version stays unknown.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	if p.Meta["pending"] != "" {
		return manager.Release{Decided: true, Outdated: true, Target: "available"}, nil
	}
	return manager.Release{Decided: true}, nil
}

// Update runs `gearlever --update PATH --yes`; a running app is skipped by GearLever.
func (*Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	out, err := sh.Combined(ctx, "", nil, "flatpak", "run", app, "--update", p.Meta["path"], "--yes")
	if err == nil && Running(out) {
		return out, manager.ErrSkipped
	}
	return out, err
}

var runningRE = regexp.MustCompile(`(?i)\brunning\b`)

// Running reports GearLever's refusal to replace an AppImage that is in use.
func Running(out string) bool { return runningRE.MatchString(out) }
