// Package brew reports and updates Homebrew formulae.
package brew

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	semverish "github.com/Rethunk-Tech/go-semverish"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Env makes brew refresh core through the API and never run a full update or prompt.
var Env = []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ASK=1", "HOMEBREW_FORCE_API_AUTO_UPDATE=1"}

const core = "homebrew/core"

// Manager is the Homebrew manager.
type Manager struct {
	manager.Judge
	cache  manager.Cache
	prefix string
	mirror string
}

// New returns the manager for the standard Linuxbrew prefix or the one `brew` is found in.
func New() *Manager {
	h, _ := os.UserHomeDir()
	m := &Manager{prefix: "/home/linuxbrew/.linuxbrew", mirror: filepath.Join(h, ".cache", "deckhand", "taps")}
	if p, err := exec.LookPath("brew"); err == nil {
		m.prefix = filepath.Dir(filepath.Dir(p))
	}
	return m
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "brew" }

// Detect reports whether brew is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("brew"); return err == nil }

// Prefixes lists the brew prefix, which holds every formula's links and kegs.
func (m *Manager) Prefixes() []string { return []string{m.prefix} }

type formula struct {
	Name       string `json:"name"`
	Tap        string `json:"tap"`
	Pinned     bool   `json:"pinned"`
	SourcePath string `json:"ruby_source_path"`
	Installed  []struct {
		Version   string `json:"version"`
		OnRequest bool   `json:"installed_on_request"`
	} `json:"installed"`
}

type outdated struct {
	Formulae []struct {
		Name    string `json:"name"`
		Current string `json:"current_version"`
	} `json:"formulae"`
}

// Installed lists on-request formulae, plus each outdated dependency-only formula.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	info, err := sh.Run(ctx, "", Env, "brew", "info", "--json=v2", "--installed")
	if err != nil {
		return nil, fmt.Errorf("brew info: %w", err)
	}
	out, err := sh.Run(ctx, "", Env, "brew", "outdated", "--json=v2", "--formula")
	if err != nil {
		return nil, fmt.Errorf("brew outdated: %w", err)
	}
	return m.Build([]byte(info), []byte(out))
}

// Build joins brew info's formulae with brew outdated's verdicts.
func (m *Manager) Build(info, out []byte) ([]manager.Pkg, error) {
	var doc struct {
		Formulae []formula `json:"formulae"`
	}
	if err := json.Unmarshal(info, &doc); err != nil {
		return nil, fmt.Errorf("parse brew info: %w", err)
	}
	var od outdated
	if err := json.Unmarshal(out, &od); err != nil {
		return nil, fmt.Errorf("parse brew outdated: %w", err)
	}
	behind := map[string]string{}
	for _, f := range od.Formulae {
		behind[f.Name] = f.Current
	}
	var pkgs []manager.Pkg
	for _, f := range doc.Formulae {
		if len(f.Installed) == 0 {
			continue
		}
		in := f.Installed[0]
		cur, isBehind := behind[f.Name]
		if !in.OnRequest && !isBehind {
			continue
		}
		p := manager.Pkg{Name: f.Name, Version: in.Version, Meta: map[string]string{"tap": f.Tap, "source": f.SourcePath}, Paths: map[string]string{}}
		if f.Tap == core && isBehind {
			p.Meta["current"] = cur
		}
		if f.Pinned {
			p.Flags = append(p.Flags, "pinned")
		}
		if !in.OnRequest {
			p.Note = "dependency"
		}
		for _, b := range m.bins(f.Name, in.Version) {
			p.Bins = append(p.Bins, b)
			p.Paths[b] = filepath.Join(m.prefix, "bin", b)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// bins lists the keg's executables that are linked into the prefix.
func (m *Manager) bins(name, version string) []string {
	var out []string
	for _, sub := range []string{"bin", "sbin"} {
		ents, err := os.ReadDir(filepath.Join(m.prefix, "Cellar", name, version, sub))
		if err != nil {
			continue
		}
		for _, e := range ents {
			if _, err := os.Lstat(filepath.Join(m.prefix, "bin", e.Name())); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	return out
}

var versionRE = regexp.MustCompile(`(?m)^\s*version\s+"([^"]+)"`)

// TapVersion reads the version a tap formula declares.
func TapVersion(ruby string) string {
	if m := versionRE.FindStringSubmatch(ruby); m != nil {
		return m[1]
	}
	return ""
}

// Latest answers for a core formula from brew outdated, and for a tap formula from the tap's own
// repository, mirrored under the deckhand cache since brew reads the tap's working tree.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	latest := p.Version
	outdated := false
	if p.Meta["tap"] == core {
		if c := p.Meta["current"]; c != "" {
			latest, outdated = c, true
		}
	} else {
		v, err := m.tapVersion(ctx, p)
		if err != nil {
			return manager.Release{}, err
		}
		if v == "" {
			return manager.Release{Flags: []string{"untracked"}, Note: "tap formula declares no version"}, nil
		}
		latest = v
		c, ok := semverish.Compare(v, p.Version)
		outdated = v != p.Version && (!ok || c > 0)
	}
	rel := manager.Release{Decided: true, Target: latest, Overall: latest}
	switch {
	case !outdated:
	case !manager.WithinMax(p, latest):
		rel.Flags = []string{"held"}
	default:
		rel.Outdated = true
	}
	return rel, nil
}

func (m *Manager) tapVersion(ctx context.Context, p manager.Pkg) (string, error) {
	tap := p.Meta["tap"]
	dir := filepath.Join(m.mirror, strings.ReplaceAll(tap, "/", "--")+".git")
	_, err := m.cache.Get("tap:"+tap, func() ([]string, error) { return nil, m.syncMirror(ctx, tap, dir) })
	if err != nil {
		return "", err
	}
	out, err := sh.Run(ctx, "", nil, "git", "-C", dir, "show", "HEAD:"+p.Meta["source"])
	if err != nil {
		return "", fmt.Errorf("read %s from tap mirror: %w", p.Name, err)
	}
	return TapVersion(out), nil
}

func (m *Manager) syncMirror(ctx context.Context, tap, dir string) error {
	if _, err := os.Stat(dir); err == nil {
		_, err = sh.Run(ctx, "", nil, "git", "-C", dir, "fetch", "--quiet", "origin", "+refs/heads/*:refs/heads/*")
		return err
	}
	repo, err := sh.Run(ctx, "", Env, "brew", "--repository", tap)
	if err != nil {
		return fmt.Errorf("brew --repository %s: %w", tap, err)
	}
	url, err := sh.Run(ctx, "", nil, "git", "-C", strings.TrimSpace(repo), "remote", "get-url", "origin")
	if err != nil {
		return fmt.Errorf("tap remote: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return fmt.Errorf("create tap mirror dir: %w", err)
	}
	_, err = sh.Run(ctx, "", nil, "git", "clone", "--bare", "--quiet", strings.TrimSpace(url), dir)
	return err
}

// Update fast-forwards a tap formula's tap, then runs `brew upgrade NAME`.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	var log string
	if tap := p.Meta["tap"]; tap != core && tap != "" {
		repo, err := sh.Run(ctx, "", Env, "brew", "--repository", tap)
		if err != nil {
			return "", fmt.Errorf("brew --repository %s: %w", tap, err)
		}
		if log, err = sh.Combined(ctx, strings.TrimSpace(repo), nil, "git", "pull", "--ff-only"); err != nil {
			return log, err
		}
	}
	out, err := sh.Combined(ctx, "", append(Env, "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1"), "brew", "upgrade", p.Name)
	return log + out, err
}
