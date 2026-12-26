// Package aur reports foreign pacman packages (AUR builds) against the AUR RPC and builds the helper command.
package aur

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the AUR manager.
type Manager struct{ manager.Judge }

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "aur" }

// Detect reports whether pacman is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("pacman"); return err == nil }

// Prefixes lists no tree: pacman installs into system dirs.
func (*Manager) Prefixes() []string { return nil }

// RPC is the AUR info endpoint; a var so tests can point it at a fake.
var RPC = "https://aur.archlinux.org/rpc/v5/info"

// Installed lists `pacman -Qm` (packages no sync repo holds) and asks the AUR for them in batches.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "pacman", "-Qm")
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != 1) { // exit 1: no foreign packages
		return nil, fmt.Errorf("pacman -Qm: %w", err)
	}
	pkgs := ParseForeign(out)
	if len(pkgs) == 0 {
		return nil, nil
	}
	latest := map[string]string{}
	for batch := range slices.Chunk(pkgs, maxArgs) {
		if err := info(ctx, batch, latest); err != nil {
			return nil, err
		}
	}
	helper := helper()
	for i := range pkgs {
		v, ok := latest[pkgs[i].Name]
		if !ok {
			pkgs[i].Flags = append(pkgs[i].Flags, "not-in-aur")
			pkgs[i].Note = "foreign package the AUR does not list"
			continue
		}
		pkgs[i].Meta["aur"] = v
		if newer(ctx, pkgs[i].Version, v) {
			pkgs[i].Meta["next"] = v
			pkgs[i].Note = helper + " " + pkgs[i].Name + " (or deckhand apply --system)"
		}
	}
	return pkgs, nil
}

// maxArgs keeps a request's URL well under the 8 KiB the AUR's server accepts.
const maxArgs = 100

// info asks the AUR for pkgs in one call and adds each version it lists to latest.
func info(ctx context.Context, pkgs []manager.Pkg, latest map[string]string) error {
	q := url.Values{}
	for _, p := range pkgs {
		q.Add("arg[]", p.Name)
	}
	var res struct {
		Error   string `json:"error"`
		Results []struct {
			Name    string `json:"Name"`
			Version string `json:"Version"`
		} `json:"results"`
	}
	if err := web.JSON(ctx, RPC+"?"+q.Encode(), "application/json", &res); err != nil {
		return err
	}
	if res.Error != "" {
		return fmt.Errorf("aur rpc: %s", res.Error)
	}
	for _, r := range res.Results {
		latest[r.Name] = r.Version
	}
	return nil
}

// ParseForeign reads `pacman -Qm` lines: "name version". A NAME-debug split package beside NAME
// is dropped: makepkg builds it from the same PKGBUILD and the AUR never lists it.
func ParseForeign(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	have := map[string]bool{}
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) == 2 {
			have[f[0]] = true
			pkgs = append(pkgs, manager.Pkg{Name: f[0], Version: f[1], Flags: []string{"system"}, Meta: map[string]string{"info_latest": "1"}})
		}
	}
	return slices.DeleteFunc(pkgs, func(p manager.Pkg) bool {
		base, ok := strings.CutSuffix(p.Name, "-debug")
		return ok && have[base]
	})
}

// newer orders pacman versions (epoch:pkgver-pkgrel) with pacman's own vercmp.
func newer(ctx context.Context, have, want string) bool {
	out, err := sh.Run(ctx, "", nil, "vercmp", have, want)
	n, perr := strconv.Atoi(strings.TrimSpace(out))
	return err == nil && perr == nil && n < 0
}

func find() string {
	for _, h := range []string{"paru", "yay"} {
		if _, err := exec.LookPath(h); err == nil {
			return h
		}
	}
	return ""
}

func helper() string {
	if h := find(); h != "" {
		return h + " -S"
	}
	return "rebuild with makepkg -si:"
}

// euid is a var so tests can run as any user.
var euid = os.Geteuid

// Transaction runs the helper as the user (it calls sudo itself). -Sua and -S --aur never refresh
// the sync databases, so neither can leave the repo packages partly upgraded.
func (*Manager) Transaction(pending, held []string, all bool) ([]string, error) {
	h := find()
	switch {
	case h == "":
		return nil, errors.New("no AUR helper (paru or yay): rebuild with makepkg -si")
	case euid() == 0:
		return nil, errors.New("AUR builds never run as root")
	}
	argv := []string{h, "-Sua"}
	if !all {
		argv = []string{h, "-S", "--aur"}
	}
	if len(held) > 0 {
		argv = append(argv, "--ignore="+strings.Join(held, ","))
	}
	if !all {
		argv = append(argv, pending...)
	}
	return argv, nil
}

// InstalledVersion reads `pacman -Q`.
func (*Manager) InstalledVersion(ctx context.Context, name string) (string, error) {
	out, err := sh.Run(ctx, "", nil, "pacman", "-Q", name)
	_, v, _ := strings.Cut(strings.TrimSpace(out), " ")
	return v, err
}

// Latest reports the pending version found by Installed.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	v := p.Meta["aur"]
	return manager.Release{Decided: true, Outdated: p.Meta["next"] != "", Target: v, Overall: v}, nil
}

// Update is never applied row by row: Transaction upgrades.
func (*Manager) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", errors.New("aur rows apply only in one transaction: deckhand apply --system")
}
