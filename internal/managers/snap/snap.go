// Package snap reports snaps; snapd refreshes them itself, so every row is info.
package snap

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager is the report-only snap manager.
type Manager struct{ manager.Judge }

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "snap" }

// Detect reports whether snap is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("snap"); return err == nil }

// Prefixes lists snap's trees.
func (*Manager) Prefixes() []string { return []string{"/snap", "/var/lib/snapd"} }

// Installed lists `snap list` and marks the snaps `snap refresh --list` names.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "snap", "list")
	if err != nil {
		return nil, fmt.Errorf("snap list: %w", err)
	}
	ref, err := sh.Run(ctx, "", nil, "snap", "refresh", "--list")
	if err != nil {
		return nil, fmt.Errorf("snap refresh --list: %w", err)
	}
	return Parse(out, ref), nil
}

// Parse joins the two tables: name, version first on every row.
func Parse(list, refresh string) []manager.Pkg {
	next := map[string]string{}
	for i, line := range strings.Split(refresh, "\n") {
		if f := strings.Fields(line); i > 0 && len(f) >= 2 {
			next[f[0]] = f[1]
		}
	}
	var pkgs []manager.Pkg
	for i, line := range strings.Split(list, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 2 {
			continue
		}
		p := manager.Pkg{Name: f[0], Version: f[1], Flags: []string{"system"}, Meta: map[string]string{"info_latest": "1"}}
		if v, ok := next[f[0]]; ok {
			p.Meta["next"] = v
			p.Note = "refresh available: " + v
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// Latest reports the pending version; the row stays info.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	if v := p.Meta["next"]; v != "" {
		return manager.Release{Decided: true, Outdated: true, Target: v, Overall: v}, nil
	}
	return manager.Release{Decided: true, Target: p.Version, Overall: p.Version}, nil
}

// Update is never applied: snapd refreshes snaps itself.
func (*Manager) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", errors.New("snap rows are report only: snapd refreshes them")
}
