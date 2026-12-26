// Package snap reports snaps, every row info, and builds the refresh command.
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

// Manager is the snap manager.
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
			p.Note = "refresh available: " + v + " (deckhand apply --system)"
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

// Transaction is `sudo snap refresh`; a held pending snap makes it name the others, since snap
// has no exclude flag.
func (*Manager) Transaction(pending, held []string, all bool) ([]string, error) {
	argv := []string{"sudo", "snap", "refresh"}
	if !all || len(held) > 0 {
		argv = append(argv, pending...)
	}
	return argv, nil
}

// InstalledVersion is the version and revision: a refresh can move the revision alone.
func (*Manager) InstalledVersion(ctx context.Context, name string) (string, error) {
	out, err := sh.Run(ctx, "", nil, "snap", "list", name)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if f := strings.Fields(line); len(f) >= 3 && f[0] == name {
			return f[1] + " (rev " + f[2] + ")", nil
		}
	}
	return "", fmt.Errorf("snap list: no %s", name)
}

// Update is never applied row by row: Transaction refreshes.
func (*Manager) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", errors.New("snap rows apply only in one transaction: deckhand apply --system")
}
