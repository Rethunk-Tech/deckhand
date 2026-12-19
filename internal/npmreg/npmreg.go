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

// RegistryFor reads publishConfig, then the scope's ~/.npmrc line, else npmjs.
func RegistryFor(pj PkgJSON, name, home string) string {
	if r := pj.PublishConfig.Registry; r != "" {
		return strings.TrimRight(r, "/")
	}
	if scope, _, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(scope, "@") {
		if b, err := os.ReadFile(filepath.Join(home, ".npmrc")); err == nil { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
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

// Release reads the registry's version list for name, capped at dist-tags.latest, without
// prereleases unless installed is one, and picks within ceiling. cache memoises the list.
func Release(ctx context.Context, cache *manager.Cache, reg, name, installed, ceiling string) (manager.Release, error) {
	vs, err := cache.Get(reg+name, func() ([]string, error) {
		var doc packument
		if err := web.JSON(ctx, reg+"/"+url.PathEscape(name), "application/vnd.npm.install-v1+json", &doc); err != nil {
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
