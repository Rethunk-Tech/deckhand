// Package cargo reports and updates `cargo install`ed crates.
package cargo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the cargo manager.
type Manager struct {
	cache manager.Cache
	home  string
}

// New returns the manager rooted at CARGO_HOME or ~/.cargo.
func New() *Manager {
	return &Manager{home: manager.CargoHome()}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "cargo" }

// Detect reports whether cargo is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("cargo"); return err == nil }

// Prefixes lists cargo's tree (home and a distinct install root).
func (m *Manager) Prefixes() []string {
	r := manager.CargoInstallRoot()
	if r == m.home {
		return []string{m.home}
	}
	return []string{m.home, r}
}

// Installed parses `cargo install --list`.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "cargo", "install", "--list")
	if err != nil {
		return nil, fmt.Errorf("cargo install --list: %w", err)
	}
	return m.Parse(out), nil
}

var headRE = regexp.MustCompile(`^(\S+) v(\S+?)(?: \((.+)\))?:$`)

// Parse reads `cargo install --list`: "name vX[ (source)]:" then indented bins.
func (m *Manager) Parse(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, " ") {
			if len(pkgs) > 0 {
				b := strings.TrimSpace(line)
				p := &pkgs[len(pkgs)-1]
				p.Bins = append(p.Bins, b)
				p.Paths[b] = filepath.Join(manager.CargoInstallRoot(), "bin", b)
			}
			continue
		}
		mm := headRE.FindStringSubmatch(line)
		if mm == nil {
			continue
		}
		p := manager.Pkg{Name: mm[1], Version: mm[2], Paths: map[string]string{}, Meta: map[string]string{}}
		if mm[3] != "" {
			p.Meta["source"] = mm[3]
		}
		pkgs = append(pkgs, p)
	}
	for i := range pkgs {
		pkgs[i].Meta["ghost_fix"] = "cargo uninstall " + pkgs[i].Name + " (if it refuses, delete its entries from ~/.cargo/.crates.toml and .crates2.json)"
	}
	return pkgs
}

// IndexPath is a crate's file in the sparse index: the layout cargo itself reads.
func IndexPath(name string) string {
	n := strings.ToLower(name)
	switch len(n) {
	case 1, 2:
		return strconv.Itoa(len(n)) + "/" + n
	case 3:
		return "3/" + n[:1] + "/" + n
	default:
		return n[:2] + "/" + n[2:4] + "/" + n
	}
}

// Latest reads the crates.io sparse index (CDN-served, unthrottled, unlike the API) without yanked releases or prereleases (unless installed
// is one). A crate built from a local path has no registry answer and stays info.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	if p.Meta["source"] != "" && !strings.HasPrefix(p.Meta["source"], "registry+") {
		return manager.Release{Flags: []string{"untracked"}, Note: "installed from " + p.Meta["source"]}, nil
	}
	keepPre := manager.IsPrerelease(p.Version)
	vs, err := m.cache.Get(p.Name, func() ([]string, error) {
		body, err := web.Text(ctx, "https://index.crates.io/"+IndexPath(p.Name))
		if err != nil {
			return nil, err
		}
		var out []string
		for line := range strings.Lines(body) {
			var v struct {
				Vers   string `json:"vers"`
				Yanked bool   `json:"yanked"`
			}
			if json.Unmarshal([]byte(line), &v) != nil {
				return nil, fmt.Errorf("crates.io index %s: bad line", p.Name)
			}
			if !v.Yanked && (keepPre || !manager.IsPrerelease(v.Vers)) {
				out = append(out, v.Vers)
			}
		}
		return out, nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(manager.Semver{}, vs, ceiling), nil
}

type receipt struct {
	Installs map[string]struct {
		Features   []string `json:"features"`
		AllFeature bool     `json:"all_features"`
		NoDefault  bool     `json:"no_default_features"`
	} `json:"installs"`
}

// UpdateArgs returns the command for target: binstall, or `cargo install` with the receipt's
// non-default feature flags, which binstall cannot carry; `cargo install` also stands in when
// cargo-binstall is not on PATH.
func (m *Manager) UpdateArgs(p manager.Pkg, target string) []string {
	spec := p.Name
	if target != "" {
		spec += "@" + target
	}
	var rc receipt
	if b, err := os.ReadFile(filepath.Join(m.home, ".crates2.json")); err == nil {
		_ = json.Unmarshal(b, &rc)
	}
	for key, in := range rc.Installs {
		if !strings.HasPrefix(key, p.Name+" ") {
			continue
		}
		var flags []string
		if len(in.Features) > 0 {
			flags = append(flags, "--features", strings.Join(in.Features, ","))
		}
		if in.AllFeature {
			flags = append(flags, "--all-features")
		}
		if in.NoDefault {
			flags = append(flags, "--no-default-features")
		}
		if len(flags) > 0 {
			return append([]string{"cargo", "install", spec}, flags...)
		}
	}
	if _, err := exec.LookPath("cargo-binstall"); err != nil {
		return []string{"cargo", "install", spec}
	}
	return []string{"cargo", "binstall", "-y", spec}
}

// Update runs UpdateArgs.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	a := m.UpdateArgs(p, target)
	return sh.Combined(ctx, "", nil, a[0], a[1:]...)
}
