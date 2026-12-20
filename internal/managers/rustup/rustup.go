// Package rustup reports and updates rustup and its toolchains.
package rustup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

const hostSuffix = "-x86_64-unknown-linux-gnu"

// Manager is the rustup manager.
type Manager struct {
	manager.Judge
	home string
}

// New returns the manager rooted at the user's home.
func New() *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{home: h}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "rustup" }

// Detect reports whether rustup is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("rustup"); return err == nil }

// Prefixes lists rustup's toolchain tree; the proxies in ~/.cargo/bin fall under cargo's.
func (m *Manager) Prefixes() []string { return []string{filepath.Join(m.home, ".rustup")} }

var checkRE = regexp.MustCompile(`(?i)^(\S+) - (up to date|update available)\s*: (\S+)(?: \([^)]*\))?(?: -> (\S+))?`)

type verdict struct {
	version, latest string
	outdated        bool
}

// ParseCheck reads `rustup check`: "NAME - up to date : V (hash date)" or
// "NAME - Update available : V (..) -> W (..)".
func ParseCheck(out string) map[string]verdict {
	res := map[string]verdict{}
	for line := range strings.Lines(out) {
		m := checkRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		v := verdict{version: m[3], latest: m[3], outdated: !strings.EqualFold(m[2], "up to date")}
		if m[4] != "" {
			v.latest = m[4]
		}
		res[m[1]] = v
	}
	return res
}

// Installed lists each toolchain and rustup itself.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	list, err := sh.Run(ctx, "", nil, "rustup", "toolchain", "list")
	if err != nil {
		return nil, fmt.Errorf("rustup toolchain list: %w", err)
	}
	// Exit 100 means updates are available, not a failure. Any other failure (offline) leaves the
	// toolchains listed with latest unknown rather than dropping every rustup row.
	chk, err := sh.Run(ctx, "", nil, "rustup", "check")
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != 100) {
		return m.Build(list, nil), nil
	}
	return m.Build(list, ParseCheck(chk)), nil
}

// Build joins the toolchain list with rustup check's verdicts.
func (m *Manager) Build(list string, checks map[string]verdict) []manager.Pkg {
	var pkgs []manager.Pkg
	for line := range strings.Lines(list) {
		full, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		if full == "" {
			continue
		}
		p := manager.Pkg{Name: strings.TrimSuffix(full, hostSuffix), Meta: map[string]string{"toolchain": full}}
		if strings.HasPrefix(full, "nightly") {
			p.Flags = append(p.Flags, "nightly")
			p.Meta["info_latest"] = "1"
		}
		if v, ok := checks[full]; ok {
			p.Version = v.version
			p.Meta["latest"] = v.latest
			if v.outdated {
				p.Meta["outdated"] = "1"
			}
		} else if isChannel(full) {
			// A channel absent from the check output has latest unknown; a nil map means the check failed.
			if checks == nil {
				p.Meta["degraded"] = "1"
				p.Note = "rustup check failed"
			}
		} else {
			// A version-named toolchain (1.100.1) is pinned and not tracked by rustup check.
			p.Version, _, _ = strings.Cut(full, "-")
			p.Flags = append(p.Flags, "pinned")
			p.Note = "pinned toolchain, not updated"
			// Stable's latest shows how far the pin trails, without offering a target.
			if st, ok := checks["stable"+hostSuffix]; ok {
				p.Meta["latest"], p.Meta["info_latest"] = st.latest, "1"
			}
		}
		pkgs = append(pkgs, p)
	}
	if v, ok := checks["rustup"]; ok {
		pkgs = append(pkgs, manager.Pkg{
			Name: "rustup", Version: v.version, Bins: []string{"rustup"},
			Paths: map[string]string{"rustup": filepath.Join(m.home, ".cargo", "bin", "rustup")},
			Meta:  map[string]string{"toolchain": "rustup", "latest": v.latest, "outdated": cond(v.outdated)},
		})
	}
	return pkgs
}

func isChannel(full string) bool {
	for _, c := range []string{"stable", "beta", "nightly"} {
		if strings.HasPrefix(full, c) {
			return true
		}
	}
	return false
}

func cond(b bool) string {
	if b {
		return "1"
	}
	return ""
}

// Latest answers from the rustup check recorded at listing time; rustup moves to its latest or not at all.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	latest := p.Meta["latest"]
	rel := manager.Release{Decided: true, Target: latest, Overall: latest}
	if p.Meta["outdated"] == "" {
		return rel, nil
	}
	if !manager.WithinMax(p, latest) {
		rel.Flags = []string{"held"}
		return rel, nil
	}
	rel.Outdated = true
	return rel, nil
}

// Update runs `rustup update --no-self-update TOOLCHAIN`, or `rustup self update`.
func (*Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	if p.Meta["toolchain"] == "rustup" {
		return sh.Combined(ctx, "", nil, "rustup", "self", "update")
	}
	return sh.Combined(ctx, "", nil, "rustup", "update", "--no-self-update", p.Meta["toolchain"])
}
