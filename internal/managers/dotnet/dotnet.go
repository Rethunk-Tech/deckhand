// Package dotnet reports and updates `dotnet tool` global tools.
package dotnet

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	semverish "github.com/Rethunk-Tech/go-semverish"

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

// Compare orders dotted numeric versions of any length (NuGet allows four parts).
// A prerelease sits below its release; prereleases of the same numbers follow semver.
func (*Manager) Compare(a, b string) (int, bool) {
	an, ap := splitPre(a)
	bn, bp := splitPre(b)
	c, ok := manager.CompareDotted(an, bn)
	if !ok || c != 0 {
		return c, ok
	}
	// The numbers are equal, so semver decides on the prereleases alone.
	return semverish.Compare("0.0.0"+ap, "0.0.0"+bp)
}

// splitPre cuts v before the "-" of its prerelease, which pre keeps.
func splitPre(v string) (numeric, pre string) {
	if i := strings.IndexByte(v, '-'); i >= 0 {
		return v[:i], v[i:]
	}
	return v, ""
}

// Ceiling is the highest version within the first non-zero component, as for semver.
func (*Manager) Ceiling(cur string) (string, bool) {
	numeric, _ := splitPre(cur)
	x, ok := manager.DottedNumbers(numeric)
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

// Registration is NuGet's package metadata base; a var so tests can point it at a fake. Unlike the
// flat-container index it says which versions their author unlisted.
var Registration = "https://api.nuget.org/v3/registration5-gz-semver2"

type registrationPage struct {
	ID    string `json:"@id"`
	Items []struct {
		Entry struct {
			Version string `json:"version"`
			Listed  *bool  `json:"listed"`
		} `json:"catalogEntry"`
	} `json:"items"`
}

// listed reads every listed version of a package. NuGet inlines the pages of a small package and
// only links those of a large one.
func listed(ctx context.Context, name string) ([]string, error) {
	var index struct {
		Items []registrationPage `json:"items"`
	}
	if err := web.JSON(ctx, Registration+"/"+strings.ToLower(name)+"/index.json", "", &index); err != nil {
		return nil, err
	}
	var out []string
	for _, page := range index.Items {
		if page.Items == nil {
			if err := web.JSON(ctx, page.ID, "", &page); err != nil {
				return nil, err
			}
		}
		for _, it := range page.Items {
			if it.Entry.Listed == nil || *it.Entry.Listed {
				v, _, _ := strings.Cut(it.Entry.Version, "+") // build metadata is no part of the version
				out = append(out, v)
			}
		}
	}
	return out, nil
}

// Latest reads NuGet's listed versions without prereleases (unless installed is one).
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	keepPre := strings.Contains(p.Version, "-")
	vs, err := m.cache.Get(p.Name, func() ([]string, error) {
		vs, err := listed(ctx, p.Name)
		return slices.DeleteFunc(vs, func(v string) bool { return !keepPre && strings.Contains(v, "-") }), err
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
