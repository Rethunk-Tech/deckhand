// Package brew reports and updates Homebrew formulae.
package brew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/go-safefs"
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
	state  string
}

// New returns the manager for the standard Linuxbrew prefix or the one `brew` is found in.
func New() *Manager {
	h, _ := os.UserHomeDir()
	m := &Manager{
		prefix: "/home/linuxbrew/.linuxbrew", mirror: filepath.Join(h, ".cache", "deckhand", "taps"),
		state: filepath.Join(h, ".local", "state", "deckhand", "brew-pins.json"),
	}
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
	Name       string   `json:"name"`
	Tap        string   `json:"tap"`
	Pinned     bool     `json:"pinned"`
	Deps       []string `json:"dependencies"`
	SourcePath string   `json:"ruby_source_path"`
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
	m.prefetchTaps(ctx)
	var out string
	var oerr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		out, oerr = sh.Run(ctx, "", Env, "brew", "outdated", "--json=v2", "--formula")
	}()
	info, err := sh.Run(ctx, "", Env, "brew", "info", "--json=v2", "--installed")
	<-done
	if err != nil {
		return nil, fmt.Errorf("brew info: %w", err)
	}
	if err := oerr; err != nil {
		return nil, fmt.Errorf("brew outdated: %w", err)
	}
	return m.Build([]byte(info), []byte(out))
}

// InstalledVersion reads one formula's installed version, dependency-only or not.
func (*Manager) InstalledVersion(ctx context.Context, name string) (string, error) {
	out, err := sh.Run(ctx, "", Env, "brew", "info", "--json=v2", name)
	if err != nil {
		return "", fmt.Errorf("brew info %s: %w", name, err)
	}
	return versionOf([]byte(out))
}

func versionOf(info []byte) (string, error) {
	var doc struct {
		Formulae []formula `json:"formulae"`
	}
	if err := json.Unmarshal(info, &doc); err != nil {
		return "", fmt.Errorf("parse brew info: %w", err)
	}
	if len(doc.Formulae) == 0 || len(doc.Formulae[0].Installed) == 0 {
		return "", errors.New("not installed")
	}
	in := doc.Formulae[0].Installed
	return in[len(in)-1].Version, nil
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
	prior, stale := m.recorded()
	var pkgs []manager.Pkg
	for _, f := range doc.Formulae {
		if len(f.Installed) == 0 {
			continue
		}
		in := f.Installed[len(f.Installed)-1] // brew lists kegs oldest first
		cur, isBehind := behind[f.Name]
		if !in.OnRequest && !isBehind {
			continue
		}
		p := manager.Pkg{Name: f.Name, Version: in.Version, Meta: map[string]string{"tap": f.Tap, "source": f.SourcePath}, Paths: map[string]string{}}
		if f.Tap == core && isBehind {
			p.Meta["current"] = cur
		}
		if len(f.Deps) > 0 {
			p.Meta["deps"] = strings.Join(f.Deps, ",")
		}
		if f.Pinned {
			p.Flags = append(p.Flags, "pinned")
			if stale && !slices.Contains(prior, f.Name) {
				p.Flags = append(p.Flags, "stale-pins")
			}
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

var (
	versionRE  = regexp.MustCompile(`(?m)^  version\s+"([^"]+)"`)
	revisionRE = regexp.MustCompile(`(?m)^  revision\s+(\d+)`)
)

// TapVersion reads the version a tap formula declares, plus its own revision (_N).
func TapVersion(ruby string) string {
	m := versionRE.FindStringSubmatch(ruby)
	if m == nil {
		return ""
	}
	if r := revisionRE.FindStringSubmatch(ruby); r != nil {
		return m[1] + "_" + r[1]
	}
	return m[1]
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
		c, ok := compare(v, p.Version)
		outdated = v != p.Version && (!ok || c > 0)
	}
	rel := manager.Release{Decided: true, Target: latest, Overall: latest}
	switch {
	case !outdated:
	case !withinMax(p, latest):
		rel.Flags = []string{"held"}
	default:
		rel.Outdated = true
		rel.Major = crossesMajor(p.Version, latest)
	}
	return rel, nil
}

func (m *Manager) syncTap(ctx context.Context, tap string) (string, error) {
	dir := filepath.Join(m.mirror, strings.ReplaceAll(tap, "/", "--")+".git")
	_, err := m.cache.Get("tap:"+tap, func() ([]string, error) { return nil, m.syncMirror(ctx, tap, dir) })
	return dir, err
}

// prefetchTaps starts fetching every mirrored tap beside the brew listing, so Latest finds it
// fetched; a mirror is named after its tap, so no brew call is needed to know them.
func (m *Manager) prefetchTaps(ctx context.Context) {
	dirs, _ := filepath.Glob(filepath.Join(m.mirror, "*.git"))
	for _, d := range dirs {
		tap := strings.ReplaceAll(strings.TrimSuffix(filepath.Base(d), ".git"), "--", "/")
		go func() { _, _ = m.syncTap(ctx, tap) }()
	}
}

func (m *Manager) tapVersion(ctx context.Context, p manager.Pkg) (string, error) {
	tap := p.Meta["tap"]
	dir, err := m.syncTap(ctx, tap)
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
	// No install cleanup: its 30-day periodic run autoremoves held dependencies. Finish cleans up.
	env := append(slices.Clone(Env), "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
	out, err := sh.Combined(ctx, "", env, "brew", "upgrade", p.Name)
	return log + out, err
}

// Refresh runs `brew update`, which updates Homebrew itself and its taps.
func (*Manager) Refresh(ctx context.Context) (string, error) {
	return sh.Combined(ctx, "", Env, "brew", "update")
}

// Finish runs `brew cleanup`: old kegs, stale downloads and, unless HOMEBREW_NO_AUTOREMOVE is
// set, dependencies nothing needs any more.
func (*Manager) Finish(ctx context.Context) (string, error) {
	return sh.Combined(ctx, "", Env, "brew", "cleanup")
}

// crossesMajor reports whether latest is in a later major than installed; an unorderable pair
// never is, since brew's own verdict stands for it.
func crossesMajor(installed, latest string) bool {
	base, _ := splitRevision(installed)
	ceil, ok := manager.Semver{}.Ceiling(base)
	if !ok {
		return false
	}
	lb, _ := splitRevision(latest)
	c, ok := semverish.Compare(lb, ceil)
	return ok && c > 0
}

// pinState is the pin set recorded before a run pinned anything.
type pinState struct {
	Prior []string `json:"prior"`
}

// recorded reads the state file: stale is true when a run recorded pins it never restored.
func (m *Manager) recorded() (prior []string, stale bool) {
	prior, stale, _ = m.parseRecord()
	return prior, stale
}

func (m *Manager) parseRecord() (prior []string, stale bool, err error) {
	b, err := os.ReadFile(m.state)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var st pinState
	if json.Unmarshal(b, &st) != nil {
		return nil, true, fmt.Errorf("the brew pin record %s is damaged: check `brew list --pinned`, then delete it", m.state)
	}
	return st.Prior, true, nil
}

func (m *Manager) pinned(ctx context.Context) ([]string, error) {
	out, err := sh.Run(ctx, "", Env, "brew", "list", "--pinned")
	if err != nil {
		return nil, fmt.Errorf("brew list --pinned: %w", err)
	}
	return strings.Fields(out), nil
}

// Pin records the pin set, then pins names. A state file left by a died run is kept: its record
// is the true prior set, so Pin restores it first.
func (m *Manager) Pin(ctx context.Context, names []string) error {
	if err := m.Restore(ctx); err != nil {
		return err
	}
	cur, err := m.pinned(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(pinState{Prior: cur})
	if err != nil {
		return fmt.Errorf("encode pins: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(m.state), 0o750); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(m.state), err)
	}
	if err := safefs.WriteFileAtomic(m.state, b, 0o600); err != nil {
		return fmt.Errorf("record pins: %w", err)
	}
	if todo := without(names, cur); len(todo) > 0 {
		if _, err := sh.Run(ctx, "", Env, "brew", append([]string{"pin"}, todo...)...); err != nil {
			return err
		}
	}
	return nil
}

// Restore makes the pin set equal the recorded one, then drops the record; with no record it does nothing.
func (m *Manager) Restore(ctx context.Context) error {
	prior, stale, err := m.parseRecord()
	if err != nil {
		return err
	}
	if !stale {
		return nil
	}
	cur, err := m.pinned(ctx)
	if err != nil {
		return err
	}
	if drop := without(cur, prior); len(drop) > 0 {
		if _, err := sh.Run(ctx, "", Env, "brew", append([]string{"unpin"}, drop...)...); err != nil {
			return err
		}
	}
	if add := without(prior, cur); len(add) > 0 {
		if _, err := sh.Run(ctx, "", Env, "brew", append([]string{"pin"}, add...)...); err != nil {
			return err
		}
	}
	if err := os.Remove(m.state); err != nil {
		return fmt.Errorf("drop pin record: %w", err)
	}
	return nil
}

// without returns the names of a missing from b.
func without(a, b []string) []string {
	var out []string
	for _, n := range a {
		if !slices.Contains(b, n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
