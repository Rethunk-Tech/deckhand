// Package npm reports and updates npm's global packages in every prefix found on PATH.
package npm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/npmreg"
	"github.com/Rethunk-Tech/deckhand/internal/owner"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager is the npm global-package manager.
type Manager struct {
	cache manager.Cache
	home  string
	path  string
	// other lists trees owned by other managers (brew's prefix): a prefix inside one is theirs.
	other func() []string
}

// New returns the manager for the calling process's PATH; other names the trees to leave alone.
func New(other func() []string) *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{home: h, path: os.Getenv("PATH"), other: other}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "npm" }

// Detect reports whether npm is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("npm"); return err == nil }

// Prefixes lists the user-writable prefixes' package trees; they derive from PATH, never from a listing.
func (m *Manager) Prefixes() []string {
	var out []string
	for _, pre := range m.prefixes() {
		if m.brewed(pre) {
			continue // brew's prefix tree is already brew's
		}
		out = append(out, filepath.Join(pre, "lib", "node_modules"))
	}
	return out
}

// brewKeg lists what brew's node formula ships in lib/node_modules; brew updates those, not npm.
var brewKeg = map[string]bool{"npm": true, "node-gyp": true, "corepack": true}

func (m *Manager) brewed(pre string) bool {
	return m.other != nil && manager.Under(pre, m.other())
}

// prefixes finds each prefix holding global packages: a PATH dir named bin with a lib/node_modules sibling.
func (m *Manager) prefixes() []string {
	var out []string
	seen := map[string]bool{}
	for dir := range strings.SplitSeq(m.path, string(os.PathListSeparator)) {
		if dir == "" || filepath.Base(dir) != "bin" {
			continue
		}
		pre := filepath.Dir(dir)
		if seen[pre] {
			continue
		}
		seen[pre] = true
		if st, err := os.Stat(filepath.Join(pre, "lib", "node_modules")); err == nil && st.IsDir() {
			out = append(out, pre)
		}
	}
	return out
}

// Installed reads each prefix's lib/node_modules; a root-owned prefix reports as system.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	var pkgs []manager.Pkg
	for _, pre := range m.prefixes() {
		root := filepath.Join(pre, "lib", "node_modules")
		system := !ownedByMe(root)
		brewed := m.brewed(pre)
		ents, err := os.ReadDir(root)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", root, err)
		}
		for _, e := range ents {
			if brewed && brewKeg[e.Name()] {
				continue
			}
			names := []string{e.Name()}
			if strings.HasPrefix(e.Name(), "@") {
				sub, _ := os.ReadDir(filepath.Join(root, e.Name()))
				names = names[:0]
				for _, s := range sub {
					names = append(names, e.Name()+"/"+s.Name())
				}
			}
			for _, n := range names {
				if p, ok := m.pkg(ctx, pre, root, n, system); ok {
					pkgs = append(pkgs, p)
				}
			}
		}
	}
	return pkgs, nil
}

func (m *Manager) pkg(ctx context.Context, pre, root, name string, system bool) (manager.Pkg, bool) {
	pjPath := filepath.Join(root, filepath.FromSlash(name), "package.json")
	pj := npmreg.Read(pjPath)
	if pj.Version == "" {
		return manager.Pkg{}, false
	}
	p := manager.Pkg{
		Name: name, Version: pj.Version, Paths: map[string]string{},
		Meta: map[string]string{"pkgjson": pjPath, "prefix": pre},
	}
	for _, b := range npmreg.BinNames(pj, name) {
		p.Bins = append(p.Bins, b)
		p.Paths[b] = filepath.Join(pre, "bin", b)
	}
	// `npm link`: an install would replace the link to the working tree with the registry copy.
	if st, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name))); err == nil && st.Mode()&os.ModeSymlink != 0 {
		p.Flags = append(p.Flags, "untracked")
		p.Note = "linked with npm link"
	}
	if system {
		p.Flags = append(p.Flags, "system")
		p.Note = systemHint(ctx, filepath.Join(root, filepath.FromSlash(name)), pre, name)
	}
	return p, true
}

// systemHint names the command that updates a root-owned package: dnf when rpm owns it.
func systemHint(ctx context.Context, dir, pre, name string) string {
	if out, err := sh.Run(ctx, "", nil, "rpm", "-qf", "--qf", "%{NAME}", dir); err == nil && out != "" {
		return "owned by rpm: sudo dnf upgrade " + out
	}
	return fmt.Sprintf("root-owned: sudo npm i -g --prefix %s %s@latest", pre, name)
}

func ownedByMe(path string) bool {
	st, err := os.Stat(path)
	return err == nil && owner.Mine(st)
}

// Latest reads the registry like bun does.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	pj := npmreg.Read(p.Meta["pkgjson"])
	rc := npmreg.Files(m.home, p.Meta["prefix"])
	reg := npmreg.RegistryFor(pj, p.Name, rc...)
	return npmreg.Release(ctx, &m.cache, reg, npmreg.Auth(ctx, reg, rc...), p.Name, p.Version, ceiling)
}

// Update runs `npm i -g --prefix DIR NAME@X`. A package from another registry than npmjs
// (publishConfig, which npm install ignores) gets a temporary userconfig carrying the user's
// npmrc plus that scope's registry and token, so the token never reaches argv.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	if target == "" {
		target = "latest"
	}
	args := []string{"i", "-g", "--prefix", p.Meta["prefix"]}
	rc := npmreg.Files(m.home, p.Meta["prefix"])
	reg := npmreg.RegistryFor(npmreg.Read(p.Meta["pkgjson"]), p.Name, rc...)
	if scope, _, ok := strings.Cut(p.Name, "/"); ok && reg != "https://registry.npmjs.org" {
		f, err := scopedUserconfig(m.home, scope, reg, npmreg.Auth(ctx, reg, rc...))
		if err != nil {
			return "", err
		}
		defer func() { _ = os.Remove(f) }()
		args = append(args, "--userconfig", f)
	}
	return sh.Combined(ctx, "", nil, "npm", append(args, p.Name+"@"+target)...)
}

func scopedUserconfig(home, scope, reg, auth string) (string, error) {
	base, _ := os.ReadFile(filepath.Join(home, ".npmrc")) //nolint:gosec // G304: the user's own ~/.npmrc
	f, err := os.CreateTemp("", "deckhand-npmrc-")
	if err != nil {
		return "", fmt.Errorf("npmrc: %w", err)
	}
	body := string(base) + "\n" + scope + ":registry=" + reg + "/\n"
	if tok, ok := strings.CutPrefix(auth, "Bearer "); ok {
		body += "//" + strings.TrimPrefix(strings.TrimPrefix(reg, "https://"), "http://") + "/:_authToken=" + tok + "\n"
	}
	_, werr := f.WriteString(body)
	if cerr := f.Close(); werr != nil || cerr != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("npmrc: %w", errors.Join(werr, cerr))
	}
	return f.Name(), nil
}

// Finish garbage-collects the npm cache.
func (*Manager) Finish(ctx context.Context) (string, error) {
	return sh.Combined(ctx, "", nil, "npm", "cache", "verify")
}
