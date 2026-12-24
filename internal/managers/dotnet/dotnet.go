// Package dotnet reports and updates `dotnet tool` global tools.
package dotnet

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the dotnet global-tool manager.
type Manager struct {
	cache manager.Cache
	home  string
}

// New returns the manager rooted at the user's home.
func New() *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{home: h}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "dotnet" }

// Detect reports whether dotnet is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("dotnet"); return err == nil }

// Prefixes lists the global tools tree.
func (m *Manager) Prefixes() []string { return []string{filepath.Join(m.home, ".dotnet", "tools")} }

func numbers(v string) ([]int, bool) {
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

// Compare orders dotted numeric versions of any length (NuGet allows four parts).
// A prerelease sits below its release; prereleases of the same numbers follow semver.
func (*Manager) Compare(a, b string) (int, bool) {
	an, ap := splitPre(a)
	bn, bp := splitPre(b)
	c, ok := manager.CompareDotted(an, bn)
	if !ok || c != 0 {
		return c, ok
	}
	if ap == bp {
		return 0, true
	}
	if ap == "" {
		return 1, true
	}
	if bp == "" {
		return -1, true
	}
	return cmpPre(ap, bp), true
}

func splitPre(v string) (numeric, pre string) {
	numeric, pre, _ = strings.Cut(v, "-")
	return numeric, pre
}

func cmpPre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		if i >= len(as) {
			return -1
		}
		if i >= len(bs) {
			return 1
		}
		an, aErr := strconv.Atoi(as[i])
		bn, bErr := strconv.Atoi(bs[i])
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			if as[i] != bs[i] {
				if as[i] < bs[i] {
					return -1
				}
				return 1
			}
		}
	}
	return 0
}

// Ceiling is the highest version within the first non-zero component, as for semver.
func (*Manager) Ceiling(cur string) (string, bool) {
	x, ok := numbers(cur)
	if !ok {
		return "", false
	}
	out := make([]string, 4)
	for i := range out {
		out[i] = "999999"
	}
	for i, n := range x {
		if i >= len(out) {
			break
		}
		out[i] = strconv.Itoa(n)
		if n > 0 {
			break
		}
	}
	return strings.Join(out, "."), true
}

// Installed parses `dotnet tool list -g`.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "dotnet", "tool", "list", "-g")
	if err != nil {
		return nil, fmt.Errorf("dotnet tool list: %w", err)
	}
	return m.Parse(out), nil
}

// Parse reads the table: id, version, commands, after a header and a rule.
func (m *Manager) Parse(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] == "Package" || strings.HasPrefix(f[0], "---") {
			continue
		}
		p := manager.Pkg{Name: f[0], Version: f[1], Paths: map[string]string{}}
		for _, c := range f[2:] {
			c = strings.TrimSuffix(c, ",")
			p.Bins = append(p.Bins, c)
			p.Paths[c] = filepath.Join(m.home, ".dotnet", "tools", c)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// FlatContainer is NuGet's package index base; a var so tests can point it at a fake.
var FlatContainer = "https://api.nuget.org/v3-flatcontainer"

// Latest reads NuGet's flat-container index without prereleases (unless installed is one).
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	keepPre := strings.Contains(p.Version, "-")
	vs, err := m.cache.Get(p.Name, func() ([]string, error) {
		var doc struct {
			Versions []string `json:"versions"`
		}
		if err := web.JSON(ctx, FlatContainer+"/"+strings.ToLower(p.Name)+"/index.json", "", &doc); err != nil {
			return nil, err
		}
		var out []string
		for _, v := range doc.Versions {
			if keepPre || !strings.Contains(v, "-") {
				out = append(out, v)
			}
		}
		return out, nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(m, vs, ceiling), nil
}

// Update runs `dotnet tool update -g NAME --version X`.
func (*Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	args := []string{"tool", "update", "-g", p.Name}
	if target != "" {
		args = append(args, "--version", target)
	}
	return sh.Combined(ctx, "", nil, "dotnet", args...)
}
