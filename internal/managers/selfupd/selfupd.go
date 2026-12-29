// Package selfupd reports tools no manager covers, described in tools.toml and tools.d.
package selfupd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	semverish "github.com/Rethunk-Tech/go-semverish"
	"github.com/pelletier/go-toml/v2"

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

// NewAt returns the manager reading dir, with home for ~ in self_update files.
func NewAt(dir, home string) *Manager { return &Manager{dir: dir, home: home} }

// New returns the manager reading the user's deckhand config dir.
func New() *Manager {
	dir, _ := tools.Dir()
	h, _ := os.UserHomeDir()
	return &Manager{dir: dir, home: h}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "self" }

// load is the user's entries plus each built-in whose maker-installed binary is on PATH.
func (m *Manager) load() (map[string]tools.Tool, error) {
	t, err := tools.Load(m.dir)
	if err != nil {
		return nil, fmt.Errorf("load tools: %w", err)
	}
	for name, b := range tools.BuiltinTools() {
		if _, set := t[name]; set {
			continue
		}
		owns := func(bin string) bool { return m.under(bin, b.Home) }
		if len(b.Bins) > 0 {
			b.Bins = slices.DeleteFunc(b.Bins, func(bin string) bool { return !owns(bin) })
		}
		if owns(name) {
			t[name] = b.Tool
		}
	}
	return t, nil
}

// under reports whether bin on PATH resolves to home-relative dir, or into it.
func (m *Manager) under(bin, dir string) bool {
	path, err := exec.LookPath(bin)
	if err != nil {
		return false
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	want := filepath.Join(m.home, dir)
	if resolved, err := filepath.EvalSymlinks(want); err == nil {
		want = resolved
	}
	return target == want || strings.HasPrefix(target, want+string(filepath.Separator))
}

// Detect reports whether any tool entry applies.
func (m *Manager) Detect() bool {
	t, err := m.load()
	return err == nil && len(t) > 0
}

// Prefixes lists no tree: each tool is one binary.
func (*Manager) Prefixes() []string { return nil }

// Version returns the last version-shaped token of out, after dropping terminal styling.
func Version(out string) string { return manager.CLIVersion(out) }

// SelfUpdateOn reads the switch: "on", "off", or "unknown" when the file or key is unreadable.
func SelfUpdateOn(su *tools.SelfUpdate, home string) string {
	if su == nil {
		return "unknown"
	}
	switch {
	case su.Always:
		return "on"
	case su.DisableEnv != "":
		if v := strings.ToLower(os.Getenv(su.DisableEnv)); v == "1" || v == "true" {
			return "off"
		}
		return "on"
	}
	b, err := os.ReadFile(tools.ExpandHome(su.File, home))
	if err != nil {
		return "unknown"
	}
	var doc map[string]any
	unmarshal := json.Unmarshal
	if filepath.Ext(su.File) == ".toml" {
		unmarshal = toml.Unmarshal
	}
	if unmarshal(b, &doc) != nil {
		return "unknown"
	}
	// A dotted key walks nested tables, e.g. upgrade.auto_install.
	var v any = doc
	for k := range strings.SplitSeq(su.Key, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return "unknown"
		}
		v = m[k]
	}
	switch v := v.(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	default:
		return "unknown"
	}
}

func anyOnPath(bins []string) bool {
	for _, b := range bins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	return false
}

// Installed runs each present tool's version command, and never any other: a binary with no
// entry is not executed.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	t, err := m.load()
	if err != nil {
		return nil, err
	}
	// Version commands run concurrently; results keep name order so claims stay stable.
	names := slices.Sorted(maps.Keys(t))
	type result struct {
		p  manager.Pkg
		ok bool
	}
	res := make([]result, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			p, ok := m.list(ctx, name, t[name])
			res[i] = result{p, ok}
		})
	}
	wg.Wait()
	var pkgs []manager.Pkg
	for _, r := range res {
		if r.ok {
			pkgs = append(pkgs, r.p)
		}
	}
	return pkgs, nil
}

// list runs one tool's version command; ok is false when the tool is not installed. A failing
// command still yields a row, so one broken tool does not hide the others.
func (m *Manager) list(ctx context.Context, name string, tool tools.Tool) (manager.Pkg, bool) {
	path, lookErr := exec.LookPath(tool.Version[0])
	if installed := lookErr == nil && (len(tool.Bins) == 0 || anyOnPath(tool.Bins)); !installed {
		return manager.Pkg{}, false
	}
	cctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	out, err := sh.Run(cctx, "", nil, path, tool.Version[1:]...)
	cancel()
	bins, paths := []string{filepath.Base(path)}, map[string]string{filepath.Base(path): path}
	if len(tool.Bins) > 0 {
		bins, paths = nil, map[string]string{}
		for _, b := range tool.Bins {
			if bp, err := exec.LookPath(b); err == nil {
				bins, paths[b] = append(bins, b), bp
			}
		}
	}
	if err != nil {
		return manager.Pkg{
			Name: name, Version: "unknown", Bins: bins, Paths: paths, Meta: map[string]string{},
			Flags: []string{"lookup-failed"}, Note: "version command failed: " + err.Error(),
		}, true
	}
	state := SelfUpdateOn(tool.SelfUpdate, m.home)
	p := manager.Pkg{
		Name: name, Version: Version(out), Bins: bins, Paths: paths,
		Meta: map[string]string{"self_update": state},
		Note: "self-update: " + state,
	}
	if state == "on" {
		p.Flags = append(p.Flags, "self")
		if len(tool.Latest) > 0 {
			// The tool updates itself, so no target; a declared latest command still shows how far behind it is.
			p.Meta["info_latest"] = "1"
		}
	}
	return p, true
}

// Latest runs the entry's latest command, never when the tool updates itself (a check can apply
// the update). Output is JSON with update_available, else the last version it prints.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	t, err := m.load()
	if err != nil {
		return manager.Release{}, err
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
	t, err := m.load()
	if err != nil {
		return "", err
	}
	argv := t[p.Name].Update
	if len(argv) == 0 {
		return "", errors.New(p.Name + " has no update command")
	}
	return sh.Combined(ctx, "", nil, argv[0], argv[1:]...)
}
