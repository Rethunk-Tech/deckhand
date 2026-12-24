// Package flatpak reports and updates Flatpak apps and runtimes, per installation.
package flatpak

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager is the Flatpak manager.
type Manager struct {
	manager.Judge
	cache manager.Cache
}

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "flatpak" }

// Detect reports whether flatpak is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("flatpak"); return err == nil }

// Prefixes lists no tree: flatpak ships no PATH binaries.
func (*Manager) Prefixes() []string { return nil }

// Installed parses `flatpak list --columns=ref,installation,active,origin`; a row is keyed INSTALLATION/REF
// and carries the active commit as its version, since runtimes often carry none.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "flatpak", "list", "--columns=ref,installation,active,origin")
	if err != nil {
		return nil, fmt.Errorf("flatpak list: %w", err)
	}
	return Parse(out), nil
}

// Parse reads the tab-separated listing.
func Parse(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(f) < 3 {
			continue
		}
		pkgs = append(pkgs, manager.Pkg{
			Name: f[1] + "/" + f[0], Version: f[2],
			Meta: map[string]string{"ref": f[0], "installation": f[1]},
		})
		if len(f) > 3 {
			pkgs[len(pkgs)-1].Meta["origin"] = f[3]
		}
	}
	return pkgs
}

// Latest reports the pending commit when `flatpak remote-ls --updates` lists the ref; flatpak
// decides outdatedness by commit.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	inst := p.Meta["installation"]
	lines, err := m.cache.Get("updates:"+inst, func() ([]string, error) {
		out, err := sh.Run(ctx, "", nil, "flatpak", "remote-ls", "--updates", installationFlag(inst), "--columns=ref,commit")
		if err != nil {
			return nil, fmt.Errorf("flatpak remote-ls: %w", err)
		}
		return strings.Split(strings.TrimSpace(out), "\n"), nil
	})
	if err != nil {
		return manager.Release{}, err
	}
	for _, l := range lines {
		ref, commit, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		// The listing prefixes the kind (app/ or runtime/); `flatpak list` does not.
		if _, rest, ok := strings.Cut(ref, "/"); ok && rest == p.Meta["ref"] {
			if commit != p.Version && m.sameBuildOCI(ctx, p, ref) {
				break
			}
			return manager.Release{Decided: true, Outdated: commit != p.Version, Target: commit, Overall: commit}, nil
		}
	}
	return manager.Release{Decided: true, Target: p.Version, Overall: p.Version}, nil
}

// Update runs `flatpak update --INSTALLATION --noninteractive REF`; a refused system update names the sudo line.
func (*Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	inst, ref := p.Meta["installation"], p.Meta["ref"]
	out, err := sh.Combined(ctx, "", nil, "flatpak", "update", installationFlag(inst), "--noninteractive", ref)
	if err != nil && inst == "system" {
		return out + "\nrun: sudo flatpak update --system -y " + ref, err
	}
	return out, err
}

func installationFlag(inst string) string {
	if inst == "user" || inst == "system" {
		return "--" + inst
	}
	return "--installation=" + inst
}

// sameBuildOCI reports whether an oci+ remote's ref is the installed build: such remotes republish
// the ref under a new commit id with the same Date, and `flatpak update` finds nothing to do.
func (m *Manager) sameBuildOCI(ctx context.Context, p manager.Pkg, listedRef string) bool {
	inst, origin := p.Meta["installation"], p.Meta["origin"]
	if origin == "" {
		return false
	}
	urls, err := sh.Run(ctx, "", nil, "flatpak", "remotes", installationFlag(inst), "--columns=name,url")
	if err != nil || !OCIRemote(urls, origin) {
		return false
	}
	remote, err1 := sh.Run(ctx, "", nil, "flatpak", "remote-info", installationFlag(inst), origin, listedRef)
	local, err2 := sh.Run(ctx, "", nil, "flatpak", "info", installationFlag(inst), p.Meta["ref"])
	if err1 != nil || err2 != nil {
		return false
	}
	d := InfoDate(remote)
	return d != "" && d == InfoDate(local)
}

// OCIRemote reports whether the named remote in a `flatpak remotes --columns=name,url` listing is oci+.
func OCIRemote(out, name string) bool {
	for line := range strings.Lines(out) {
		n, url, ok := strings.Cut(strings.TrimRight(line, "\n"), "\t")
		if ok && n == name && strings.HasPrefix(url, "oci+") {
			return true
		}
	}
	return false
}

// InfoDate returns the Date field of `flatpak info` or `remote-info` output.
func InfoDate(out string) string {
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Date" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Finish removes runtimes no app needs any more.
func (*Manager) Finish(ctx context.Context) (string, error) {
	out, err := sh.Combined(ctx, "", nil, "flatpak", "uninstall", "--unused", "--noninteractive")
	if err != nil {
		out += "\nrun: sudo flatpak uninstall --system --unused -y"
	}
	return out, err
}
