// Package bun reports and updates bun's global packages.
package bun

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/npmreg"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager is the bun global-package manager.
type Manager struct {
	cache manager.Cache
	home  string
}

// New returns the manager rooted at the user's home.
func New() *Manager {
	home, _ := os.UserHomeDir()
	return &Manager{home: home}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "bun" }

// Detect reports whether bun is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("bun"); return err == nil }

// Prefixes lists bun's global tree.
func (m *Manager) Prefixes() []string { return []string{filepath.Join(m.home, ".bun")} }

// Installed parses `bun pm ls -g`.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "bun", "pm", "ls", "-g")
	if err != nil {
		return nil, fmt.Errorf("bun pm ls -g: %w", err)
	}
	return m.Parse(out), nil
}

// Parse reads the tree `bun pm ls -g` prints.
func (m *Manager) Parse(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		_, spec, ok := strings.Cut(sc.Text(), "── ")
		if !ok {
			continue
		}
		at := strings.LastIndex(spec, "@")
		if at <= 0 {
			continue
		}
		name, ver := spec[:at], spec[at+1:]
		p := manager.Pkg{Name: name, Version: ver, Paths: map[string]string{}, Meta: map[string]string{}}
		root := filepath.Join(m.home, ".bun", "install", "global", "node_modules", filepath.FromSlash(name))
		p.Meta["pkgjson"] = filepath.Join(root, "package.json")
		for _, b := range npmreg.BinNames(npmreg.Read(p.Meta["pkgjson"]), name) {
			p.Bins = append(p.Bins, b)
			p.Paths[b] = filepath.Join(m.home, ".bun", "bin", b)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// Latest reads the registry's version list, capped at dist-tags.latest, without prereleases
// unless the installed version is one.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	pj := npmreg.Read(p.Meta["pkgjson"])
	rc := npmreg.Files(m.home, "")
	reg := npmreg.RegistryFor(pj, p.Name, rc...)
	return npmreg.Release(ctx, &m.cache, reg, npmreg.Auth(ctx, reg, rc...), p.Name, p.Version, ceiling)
}

// Update runs `bun add -g NAME@X`.
func (*Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	if target == "" {
		target = "latest"
	}
	return sh.Combined(ctx, "", nil, "bun", "add", "-g", p.Name+"@"+target)
}
