// Package uv reports and updates `uv tool` installs.
package uv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	safefs "github.com/Rethunk-Tech/go-safefs"
	"github.com/pelletier/go-toml/v2"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the uv tool manager.
type Manager struct {
	cache manager.Cache
	home  string
	state string
}

// New returns the manager for the user's uv tool dirs.
func New() *Manager {
	home, _ := os.UserHomeDir()
	return &Manager{home: home, state: filepath.Join(home, ".local", "state", "deckhand", "uv-specifiers.json")}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "uv" }

// Detect reports whether uv is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("uv"); return err == nil }

// Prefixes lists uv's tool and Python trees, never a parent: UV_TOOL_DIR may sit in the home itself.
func (*Manager) Prefixes() []string {
	return []string{manager.UVToolDir(), manager.UVPythonInstallDir()}
}

// Compare orders PEP 440 versions.
func (*Manager) Compare(a, b string) (int, bool) {
	va, oka := parse(a)
	vb, okb := parse(b)
	if !oka || !okb {
		return 0, false
	}
	return compare(va, vb), true
}

// Ceiling is the first dev release of the next major, which sorts below every release of it.
func (*Manager) Ceiling(cur string) (string, bool) {
	v, ok := parse(cur)
	if !ok {
		return "", false
	}
	return nextMajor(v) + ".dev0", true
}

// Installed parses `uv tool list --show-version-specifiers`.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "uv", "tool", "list", "--show-version-specifiers")
	if err != nil {
		return nil, fmt.Errorf("uv tool list: %w", err)
	}
	return append(m.Parse(out), m.pythons(ctx)...), nil
}

var headRE = regexp.MustCompile(`^(\S+) v(\S+)(?: \[required:\s*(.*)\])?$`)

// Parse reads the list: "name vX [required: SPEC]" then "- bin" lines.
func (m *Manager) Parse(out string) []manager.Pkg {
	recorded := m.recorded()
	units, allUnit := m.upgradeUnits()
	var pkgs []manager.Pkg
	own := false
	lines := strings.Split(out, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if b, ok := strings.CutPrefix(line, "- "); ok {
			if own && len(pkgs) > 0 {
				p := &pkgs[len(pkgs)-1]
				p.Bins = append(p.Bins, b)
				p.Paths[b] = filepath.Join(manager.UVToolBinDir(), b)
			}
			continue
		}
		if strings.Contains(line, "[required:") && !strings.HasSuffix(line, "]") && i+1 < len(lines) {
			i++
			line += strings.TrimSpace(lines[i])
		}
		mm := headRE.FindStringSubmatch(line)
		if mm == nil {
			own = false
			continue
		}
		own = true
		p := manager.Pkg{Name: mm[1], Version: mm[2], Paths: map[string]string{}, Meta: map[string]string{"spec": mm[3]}}
		p.Meta["ghost_fix"] = "uv tool install --force " + p.Name
		switch {
		case strings.Contains(mm[3], "git+"):
			p.Flags = append(p.Flags, "untracked")
			p.Note = "installed from " + mm[3]
		case mm[3] != "" && recorded[p.Name] != mm[3]:
			p.Flags = append(p.Flags, "pinned")
			p.Note = fmt.Sprintf("specifier %q not written by deckhand; reinstall: uv tool install -U %s", mm[3], p.Name)
		}
		u := units[p.Name]
		if u == "" {
			u = allUnit
		}
		if u != "" {
			p.Flags = append(p.Flags, "self")
			p.Meta["info_latest"] = "1"
			p.Note = u + " upgrades it"
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// upgradeUnits maps each package that an enabled user service upgrades with `uv tool upgrade` to
// that unit's name. allUnit is set when a unit runs `uv tool upgrade --all`.
func (*Manager) upgradeUnits() (map[string]string, string) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return nil, ""
	}
	dir := filepath.Join(cfg, "systemd", "user")
	enabled := func(unit string) bool {
		hits, _ := filepath.Glob(filepath.Join(dir, "*.wants", unit))
		return len(hits) > 0
	}
	out := map[string]string{}
	var allUnit string
	svcs, _ := filepath.Glob(filepath.Join(dir, "*.service"))
	for _, svc := range svcs {
		base := strings.TrimSuffix(filepath.Base(svc), ".service")
		timer := base + ".timer"
		var unit string
		switch {
		case enabled(timer):
			unit = timer
		case enabled(base + ".service"):
			unit = base + ".service"
		default:
			continue
		}
		b, err := os.ReadFile(svc) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(b)) {
			cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
			if !ok {
				continue
			}
			all, names := parseUpgrade(cmd)
			if all {
				allUnit = unit
			}
			for _, n := range names {
				out[n] = unit
			}
		}
	}
	return out, allUnit
}

func parseUpgrade(cmd string) (all bool, names []string) {
	s := strings.TrimLeft(cmd, "-@:+! ")
	for _, wrap := range []string{" -c ", " -lc "} {
		if i := strings.Index(s, wrap); i >= 0 {
			s = strings.Trim(strings.TrimSpace(s[i+len(wrap):]), `"'`)
			break
		}
	}
	fields := strings.Fields(s)
	i := 0
	if i < len(fields) && (fields[i] == "env" || strings.HasSuffix(fields[i], "/env")) {
		i++
		for i < len(fields) && strings.Contains(fields[i], "=") {
			i++
		}
	}
	if i >= len(fields) {
		return false, nil
	}
	if bin := fields[i]; bin != "uv" && !strings.HasSuffix(bin, "/uv") {
		return false, nil
	}
	i++
	if i+1 >= len(fields) || fields[i] != "tool" || fields[i+1] != "upgrade" {
		return false, nil
	}
	for _, a := range fields[i+2:] {
		switch {
		case a == "--all":
			all = true
		case strings.HasPrefix(a, "-"):
		default:
			names = append(names, a)
		}
	}
	return all, names
}

func (m *Manager) recorded() map[string]string {
	out := map[string]string{}
	if b, err := os.ReadFile(m.state); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

type pypiDoc struct {
	Releases map[string][]struct {
		Yanked bool `json:"yanked"`
	} `json:"releases"`
}

// Latest reads PyPI's JSON: no fully yanked versions, no pre or dev releases unless installed is one.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	if minor := p.Meta["python"]; minor != "" {
		return m.pythonLatest(ctx, minor, p.Version, ceiling)
	}
	keepPre := false
	if v, ok := parse(p.Version); ok {
		keepPre = v.prerelease()
	}
	vs, err := m.cache.Get(p.Name, func() ([]string, error) {
		var doc pypiDoc
		if err := web.JSON(ctx, "https://pypi.org/pypi/"+p.Name+"/json", "", &doc); err != nil {
			return nil, err
		}
		var out []string
		for ver, files := range doc.Releases {
			v, ok := parse(ver)
			if !ok || (v.prerelease() && !keepPre) || allYanked(files) {
				continue
			}
			out = append(out, ver)
		}
		return out, nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(m, vs, ceiling), nil
}

func allYanked(files []struct {
	Yanked bool `json:"yanked"`
},
) bool {
	if len(files) == 0 {
		return true
	}
	for _, f := range files {
		if !f.Yanked {
			return false
		}
	}
	return true
}

type receipt struct {
	Tool struct {
		Requirements []map[string]any `toml:"requirements"`
		Python       string           `toml:"python"`
	} `toml:"tool"`
}

// UpdateArgs rebuilds the uv command from the receipt's python, extras and extra requirements.
// overall is the highest release overall; a major ceiling becomes a range, a hold an exact pin.
func (m *Manager) UpdateArgs(p manager.Pkg, target, overall string) ([]string, error) {
	var rc receipt
	b, err := os.ReadFile(filepath.Join(manager.UVToolDir(), p.Name, "uv-receipt.toml"))
	if err != nil {
		return nil, fmt.Errorf("read receipt of %s: %w", p.Name, err)
	}
	if err := toml.NewDecoder(bytes.NewReader(b)).Decode(&rc); err != nil {
		return nil, fmt.Errorf("parse receipt of %s: %w", p.Name, err)
	}
	spec := p.Meta["spec"]
	if spec == "" && p.Meta["hold_max"] == "" && target == overall {
		return []string{"uv", "tool", "upgrade", p.Name}, nil
	}
	args := []string{"uv", "tool", "install", "-U"}
	if rc.Tool.Python != "" {
		args = append(args, "--python", rc.Tool.Python)
	}
	name := p.Name
	for i, r := range rc.Tool.Requirements {
		if i == 0 {
			// Its specifier is replaced below; any other source cannot be.
			r = maps.Clone(r)
			delete(r, "specifier")
			if r["git"] != nil {
				return nil, fmt.Errorf("%s is installed from git", p.Name)
			}
			if name, err = manager.UVRequirement(r); err != nil {
				return nil, err
			}
			continue
		}
		w, err := manager.UVRequirement(r)
		if err != nil {
			return nil, err
		}
		args = append(args, "--with", w)
	}
	switch {
	case target == overall && p.Meta["hold_max"] == "":
		args = append(args, name)
	case p.Meta["hold_max"] != "":
		args = append(args, name+"=="+target)
	default:
		v, ok := parse(p.Version)
		if !ok {
			return nil, fmt.Errorf("unparseable installed version %q", p.Version)
		}
		args = append(args, fmt.Sprintf("%s>=%s,<%s", name, p.Version, nextMajor(v)))
	}
	return args, nil
}

// Update runs UpdateArgs and records the specifier it wrote.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	if minor := p.Meta["python"]; minor != "" {
		return sh.Combined(ctx, "", nil, "uv", "python", "upgrade", minor)
	}
	rel, err := m.Latest(ctx, p, "")
	if err != nil {
		return "", err
	}
	args, err := m.UpdateArgs(p, target, rel.Overall)
	if err != nil {
		return "", err
	}
	out, err := sh.Combined(ctx, "", nil, args[0], args[1:]...)
	if err != nil {
		return out, err
	}
	return out, m.record(ctx, p.Name)
}

// record stores the specifier now in the receipt, so a later report knows deckhand wrote it.
func (m *Manager) record(ctx context.Context, name string) error {
	out, err := sh.Run(ctx, "", nil, "uv", "tool", "list", "--show-version-specifiers")
	if err != nil {
		return fmt.Errorf("re-read uv tools: %w", err)
	}
	rec := m.recorded()
	delete(rec, name)
	for _, p := range m.Parse(out) {
		if p.Name == name && p.Meta["spec"] != "" {
			rec[name] = p.Meta["spec"]
		}
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode specifiers: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(m.state), 0o750); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	if err := safefs.WriteFileAtomic(m.state, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", m.state, err)
	}
	return nil
}

type pyEntry struct {
	Version string  `json:"version"`
	Path    *string `json:"path"`
	Variant string  `json:"variant"`
	Impl    string  `json:"implementation"`
}

func pyList(ctx context.Context, args ...string) ([]pyEntry, error) {
	out, err := sh.Run(ctx, "", nil, "uv", append([]string{"python", "list", "--output-format", "json"}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("uv python list: %w", err)
	}
	var es []pyEntry
	if err := json.Unmarshal([]byte(out), &es); err != nil {
		return nil, fmt.Errorf("parse uv python list: %w", err)
	}
	return es, nil
}

// pythons lists the uv-managed interpreters, one row per minor. A failed listing yields none:
// the tools stay reportable.
func (m *Manager) pythons(ctx context.Context) []manager.Pkg {
	es, err := pyList(ctx, "--only-installed")
	if err != nil {
		return nil
	}
	root := manager.UVPythonInstallDir() + string(os.PathSeparator)
	var pkgs []manager.Pkg
	seen := map[string]bool{}
	for _, e := range es {
		if e.Path == nil || !strings.HasPrefix(*e.Path, root) || e.Impl != "cpython" || e.Variant != "default" {
			continue
		}
		parts := strings.Split(e.Version, ".")
		if len(parts) < 2 {
			continue
		}
		minor := parts[0] + "." + parts[1]
		if seen[minor] {
			continue
		}
		seen[minor] = true
		name := "python" + minor
		p := manager.Pkg{Name: name, Version: e.Version, Meta: map[string]string{"python": minor}, Paths: map[string]string{}}
		if link := filepath.Join(manager.UVPythonBinDir(), name); lexists(link) {
			p.Bins = []string{name}
			p.Paths[name] = link
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

func lexists(path string) bool { _, err := os.Lstat(path); return err == nil }

// pythonLatest takes the downloads uv lists for the minor; uv hides one that is not newer.
func (m *Manager) pythonLatest(ctx context.Context, minor, installed, ceiling string) (manager.Release, error) {
	vs, err := m.cache.Get("python:"+minor, func() ([]string, error) {
		es, err := pyList(ctx, "--all-versions")
		if err != nil {
			return nil, err
		}
		var out []string
		for _, e := range es {
			if e.Path == nil && e.Impl == "cpython" && e.Variant == "default" && strings.HasPrefix(e.Version, minor+".") {
				out = append(out, e.Version)
			}
		}
		return out, nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(m, append(slices.Clone(vs), installed), ceiling), nil
}

// Finish prunes unreachable cache entries. A live `uv run` or `uvx` holds the cache lock, so
// that is a skip, after a short wait rather than uv's five minutes.
func (*Manager) Finish(ctx context.Context) (string, error) {
	out, err := sh.Combined(ctx, "", []string{"UV_LOCK_TIMEOUT=10"}, "uv", "cache", "prune")
	if err != nil && strings.Contains(out, "waiting for lock") {
		return out, manager.ErrSkipped
	}
	return out, err
}
