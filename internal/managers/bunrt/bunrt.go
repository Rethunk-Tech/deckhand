// Package bunrt reports and updates the bun runtime itself.
package bunrt

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	semverish "github.com/Rethunk-Tech/go-semverish"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the bun runtime manager.
type Manager struct{ manager.Judge }

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "bunrt" }

// Detect reports whether bun is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("bun"); return err == nil }

// Prefixes lists no tree: bun's own tree belongs to the bun manager.
func (*Manager) Prefixes() []string { return nil }

// Installed reads `bun --version`.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	path, err := exec.LookPath("bun")
	if err != nil {
		return nil, fmt.Errorf("find bun: %w", err)
	}
	out, err := sh.Run(ctx, "", nil, path, "--version")
	if err != nil {
		return nil, fmt.Errorf("bun --version: %w", err)
	}
	return []manager.Pkg{{
		Name: "bun", Version: strings.TrimSpace(out), Bins: []string{"bun"}, Paths: map[string]string{"bun": path},
	}}, nil
}

// Latest reads the npm registry's `bun` dist-tags.latest (`bun upgrade` has no dry run). Bun
// moves to its latest or not at all, so a hold ceiling blocks it.
func (*Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	var tags struct {
		Latest string `json:"latest"`
	}
	if err := web.JSON(ctx, "https://registry.npmjs.org/-/package/bun/dist-tags", "", &tags); err != nil {
		return manager.Release{}, err
	}
	rel := manager.Release{Decided: true, Target: tags.Latest, Overall: tags.Latest}
	if c, ok := semverish.Compare(tags.Latest, p.Version); !ok || c <= 0 {
		return rel, nil
	}
	if !manager.WithinMax(p, tags.Latest) {
		rel.Flags = []string{"held"}
		return rel, nil
	}
	rel.Outdated = true
	return rel, nil
}

// Update runs `bun upgrade`.
func (*Manager) Update(ctx context.Context, _ manager.Pkg, _ string) (string, error) {
	return sh.Combined(ctx, "", nil, "bun", "upgrade")
}
