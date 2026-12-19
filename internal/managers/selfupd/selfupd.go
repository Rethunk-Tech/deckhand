// Package selfupd reports tools no manager covers, described in tools.toml and tools.d.
package selfupd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	semverish "github.com/Rethunk-Tech/go-semverish"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

const cmdTimeout = 15 * time.Second

// Manager runs the version, latest and update commands of each configured tool.
type Manager struct {
	manager.Judge
	dir  string
	home string
}

// New returns the manager reading the user's deckhand config dir.
func New() *Manager {
	dir, _ := tools.Dir()
	h, _ := os.UserHomeDir()
	return &Manager{dir: dir, home: h}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "self" }

// Detect reports whether any tool entry exists.
func (m *Manager) Detect() bool {
	t, err := tools.Load(m.dir)
	return err == nil && len(t) > 0
}

// Prefixes lists no tree: each tool is one binary.
func (*Manager) Prefixes() []string { return nil }

var versionRE = regexp.MustCompile(`\d+(?:\.\d+)+(?:[-+][0-9A-Za-z.]+)?`)

// Version returns the last version-shaped token of out.
func Version(out string) string {
	all := versionRE.FindAllString(out, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

// SelfUpdateOn reads the switch: "on", "off", or "unknown" when the file or key is unreadable.
func SelfUpdateOn(su *tools.SelfUpdate, home string) string {
	if su == nil {
		return "unknown"
	}
	b, err := os.ReadFile(tools.ExpandHome(su.File, home))
	if err != nil {
		return "unknown"
	}
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil {
		return "unknown"
	}
	switch v := doc[su.Key].(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	default:
		return "unknown"
	}
}

// Installed runs each present tool's version command, and never any other: a binary with no
// entry is not executed.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	t, err := tools.Load(m.dir)
	if err != nil {
		return nil, fmt.Errorf("load tools: %w", err)
	}
	var pkgs []manager.Pkg
	for name, tool := range t {
		path, err := exec.LookPath(tool.Version[0])
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, cmdTimeout)
		out, err := sh.Run(cctx, "", nil, path, tool.Version[1:]...)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("%s version: %w", name, err)
		}
		base := filepath.Base(path)
		state := SelfUpdateOn(tool.SelfUpdate, m.home)
		p := manager.Pkg{
			Name: name, Version: Version(out), Bins: []string{base}, Paths: map[string]string{base: path},
			Meta: map[string]string{"self_update": state},
			Note: "self-update: " + state,
		}
		if state == "on" {
			p.Flags = append(p.Flags, "self")
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// Latest runs the entry's latest command, never when the tool updates itself (a check can apply
// the update). Output is JSON with update_available, else the last version it prints.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	t, err := tools.Load(m.dir)
	if err != nil {
		return manager.Release{}, fmt.Errorf("load tools: %w", err)
	}
	tool := t[p.Name]
	if len(tool.Latest) == 0 {
		return manager.Release{Flags: []string{"untracked"}, Note: "no latest command: outdatedness unknown"}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	out, err := sh.Run(cctx, "", nil, tool.Latest[0], tool.Latest[1:]...)
	if err != nil {
		return manager.Release{}, fmt.Errorf("%s latest: %w", p.Name, err)
	}
	return Judge(out, p.Version), nil
}

// Judge turns a latest command's output into a verdict.
func Judge(out, installed string) manager.Release {
	var doc struct {
		Available *bool  `json:"update_available"`
		Message   string `json:"message"`
	}
	if json.Unmarshal([]byte(out), &doc) == nil && doc.Available != nil {
		latest := installed
		if v := Version(doc.Message); *doc.Available && v != "" {
			latest = v
		}
		return manager.Release{Decided: true, Outdated: *doc.Available, Target: latest, Overall: latest}
	}
	latest := Version(out)
	c, ok := semverish.Compare(latest, installed)
	return manager.Release{Decided: true, Outdated: ok && c > 0, Target: latest, Overall: latest}
}

// Update runs the entry's update command; with none the tool cannot be updated by deckhand.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	t, err := tools.Load(m.dir)
	if err != nil {
		return "", fmt.Errorf("load tools: %w", err)
	}
	argv := t[p.Name].Update
	if len(argv) == 0 {
		return "", errors.New(p.Name + " has no update command")
	}
	return sh.Combined(ctx, "", nil, argv[0], argv[1:]...)
}
