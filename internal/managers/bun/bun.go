// Package bun reports and updates bun's global packages.
package bun

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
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
		for _, b := range binNames(p.Meta["pkgjson"], name) {
			p.Bins = append(p.Bins, b)
			p.Paths[b] = filepath.Join(m.home, ".bun", "bin", b)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

type pkgJSON struct {
	Bin           json.RawMessage `json:"bin"`
	PublishConfig struct {
		Registry string `json:"registry"`
	} `json:"publishConfig"`
}

func readPkg(path string) pkgJSON {
	var pj pkgJSON
	if b, err := os.ReadFile(path); err == nil { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		_ = json.Unmarshal(b, &pj)
	}
	return pj
}

func binNames(pkgPath, name string) []string {
	pj := readPkg(pkgPath)
	var asMap map[string]string
	if json.Unmarshal(pj.Bin, &asMap) == nil {
		names := make([]string, 0, len(asMap))
		for k := range asMap {
			names = append(names, k)
		}
		slices.Sort(names)
		return names
	}
	var asStr string
	if json.Unmarshal(pj.Bin, &asStr) == nil && asStr != "" {
		return []string{name[strings.LastIndex(name, "/")+1:]}
	}
	return nil
}

// registryFor reads publishConfig, then the scope's ~/.npmrc line, else npmjs.
func (m *Manager) registryFor(p manager.Pkg) string {
	if r := readPkg(p.Meta["pkgjson"]).PublishConfig.Registry; r != "" {
		return strings.TrimRight(r, "/")
	}
	if scope, _, ok := strings.Cut(p.Name, "/"); ok && strings.HasPrefix(scope, "@") {
		if b, err := os.ReadFile(filepath.Join(m.home, ".npmrc")); err == nil {
			for line := range strings.Lines(string(b)) {
				if v, ok := strings.CutPrefix(strings.TrimSpace(line), scope+":registry="); ok {
					return strings.TrimRight(v, "/")
				}
			}
		}
	}
	return "https://registry.npmjs.org"
}

type packument struct {
	DistTags map[string]string          `json:"dist-tags"`
	Versions map[string]json.RawMessage `json:"versions"`
}

// Latest reads the registry's version list, capped at dist-tags.latest, without prereleases
// unless the installed version is one.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	reg := m.registryFor(p)
	vs, err := m.cache.Get(reg+p.Name, func() ([]string, error) {
		var doc packument
		u := reg + "/" + url.PathEscape(p.Name)
		if err := web.JSON(ctx, u, "application/vnd.npm.install-v1+json", &doc); err != nil {
			return nil, err
		}
		return Filter(doc.Versions, doc.DistTags["latest"], p.Version), nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(manager.Semver{}, vs, ceiling), nil
}

// Filter keeps versions at or below the latest tag and drops prereleases unless installed is one.
func Filter(all map[string]json.RawMessage, latest, installed string) []string {
	keepPre := manager.IsPrerelease(installed)
	var out []string
	for v := range all {
		if !keepPre && manager.IsPrerelease(v) {
			continue
		}
		if latest != "" {
			if c, ok := (manager.Semver{}).Compare(v, latest); !ok || c > 0 {
				continue
			}
		}
		out = append(out, v)
	}
	return out
}

// Update runs `bun add -g NAME@X`.
func (*Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	if target == "" {
		target = "latest"
	}
	return sh.Combined(ctx, "", nil, "bun", "add", "-g", p.Name+"@"+target)
}
