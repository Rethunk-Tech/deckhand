// Package npmreg reads the npm registry for the managers whose packages come from it.
package npmreg

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// PkgJSON is the part of package.json deckhand reads.
type PkgJSON struct {
	Name          string          `json:"name"`
	Version       string          `json:"version"`
	Bin           json.RawMessage `json:"bin"`
	PublishConfig struct {
		Registry string `json:"registry"`
	} `json:"publishConfig"`
}

// Read parses the package.json at path; a missing or broken file reads as empty.
func Read(path string) PkgJSON {
	var pj PkgJSON
	if b, err := os.ReadFile(path); err == nil { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		_ = json.Unmarshal(b, &pj)
	}
	return pj
}

// BinNames lists the executables a package.json declares.
func BinNames(pj PkgJSON, name string) []string {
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

// Files lists the npmrc files npm reads, highest precedence first: the user's, then the prefix's.
func Files(home, prefix string) []string {
	fs := []string{filepath.Join(home, ".npmrc")}
	if prefix != "" {
		fs = append(fs, filepath.Join(prefix, "etc", "npmrc"))
	}
	return fs
}

// rcValue returns the first value of key across the npmrc files.
func rcValue(files []string, key string) (string, bool) {
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // G304: the path is built from the host's own config, never from fetched text
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
				return strings.TrimSpace(v), true
			}
		}
	}
	return "", false
}

// RegistryFor reads publishConfig, then the scope's registry line in the npmrc files, else npmjs.
func RegistryFor(pj PkgJSON, name string, files ...string) string {
	if r := pj.PublishConfig.Registry; r != "" {
		return strings.TrimRight(r, "/")
	}
	if scope, _, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(scope, "@") {
		if v, ok := rcValue(files, scope+":registry"); ok {
			return strings.TrimRight(v, "/")
		}
	}
	return "https://registry.npmjs.org"
}

// Auth returns the Authorization header value for reg: the npmrc `//host/path/:_authToken` as a
// Bearer token, else `gh auth token` for GitHub Packages; empty when there is none.
func Auth(ctx context.Context, reg string, files ...string) string {
	u, err := url.Parse(reg)
	if err != nil || u.Host == "" {
		return ""
	}
	for p := strings.TrimRight(u.Host+u.Path, "/"); p != ""; {
		if v, ok := rcValue(files, "//"+p+"/:_authToken"); ok {
			if v = os.Expand(v, os.Getenv); v != "" {
				return "Bearer " + v
			}
		}
		i := strings.LastIndex(p, "/")
		if i < 0 {
			break
		}
		p = p[:i]
	}
	if u.Host == "npm.pkg.github.com" {
		return web.GitHubAuth(ctx)
	}
	return ""
}

type packument struct {
	DistTags map[string]string          `json:"dist-tags"`
	Versions map[string]json.RawMessage `json:"versions"`
}

// Lookup reads package.json and npmrc, then Release.
func Lookup(ctx context.Context, cache *manager.Cache, home, prefix string, p manager.Pkg, ceiling string) (manager.Release, error) {
	pj := Read(p.Meta["pkgjson"])
	rc := Files(home, prefix)
	reg := RegistryFor(pj, p.Name, rc...)
	return Release(ctx, cache, reg, Auth(ctx, reg, rc...), p.Name, p.Version, ceiling)
}

// Release reads the registry's version list for name, capped at dist-tags.latest, without
// prereleases unless installed is one, and picks within ceiling. cache memoises the list.
func Release(ctx context.Context, cache *manager.Cache, reg, auth, name, installed, ceiling string) (manager.Release, error) {
	vs, err := cache.Get(reg+name, func() ([]string, error) {
		var doc packument
		if err := web.JSONAuth(ctx, reg+"/"+url.PathEscape(name), "application/vnd.npm.install-v1+json", auth, &doc); err != nil {
			return nil, err
		}
		return Filter(doc.Versions, doc.DistTags["latest"], installed), nil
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
