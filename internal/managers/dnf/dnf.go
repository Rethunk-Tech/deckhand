// Package dnf reports rpm updates, looks up single rpm-owned tools and builds the upgrade command.
package dnf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager is the dnf manager.
type Manager struct {
	manager.Judge
	// Alias lets a filter name a row without its arch; set by --system.
	Alias bool
}

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "dnf" }

// Detect reports whether dnf is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("dnf"); return err == nil }

// Prefixes lists no tree: system dirs are not user-writable, so unowned never looks there.
func (*Manager) Prefixes() []string { return nil }

var (
	pkgRE      = regexp.MustCompile(`^(\S+)\.(x86_64|noarch|i686|aarch64|src)\s+(\S+)\s+(\S+)$`)
	progressRE = regexp.MustCompile(`^\s*(.+?)\s+\d+% \|`)
)

// checkUpdateTimeout leaves room for a cold metadata refresh.
var checkUpdateTimeout = 5 * time.Minute

// Installed runs `dnf check-update --assumeno` (stdin closed; exit 100 means updates): the plain
// form, since --json prints {} and exit 0 even when a repo fails GPG verification.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	ctx, cancel := context.WithTimeout(ctx, checkUpdateTimeout)
	defer cancel()
	SeedKeys("/var/cache/libdnf5", userCache())
	out, err := sh.Combined(ctx, "", nil, "dnf", "check-update", "--assumeno")
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != 100) {
		return nil, fmt.Errorf("dnf check-update: %w", err)
	}
	pkgs := Parse(out)
	// Only a run that lists nothing but a warning can have lost every repo.
	if len(pkgs) == 1 && pkgs[0].Meta["failed"] != "" {
		if failed, _ := strconv.Atoi(pkgs[0].Meta["failed"]); failed >= enabledRepos(ctx) {
			return nil, fmt.Errorf("dnf check-update: every repo failed: %s", pkgs[0].Note)
		}
	}
	if len(pkgs) > 0 {
		fillInstalled(ctx, pkgs)
	}
	for _, p := range pkgs {
		if i := strings.LastIndex(p.Name, "."); m.Alias && i > 0 {
			p.Meta["alias"] = p.Name[:i]
		}
	}
	return pkgs, nil
}

// enabledRepos counts the enabled repos, 0 when dnf cannot say. check-update names only the repos it
// refreshed, not those it read from its cache.
func enabledRepos(ctx context.Context) int {
	out, err := sh.Run(ctx, "", nil, "dnf", "repo", "list", "--enabled", "--json")
	var repos []struct{}
	if err != nil || json.Unmarshal([]byte(out), &repos) != nil {
		return 0
	}
	return len(repos)
}

func userCache() string {
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "libdnf5")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".cache", "libdnf5")
}

// SeedKeys copies the repo_gpgcheck keys root imported (<rootCache>/<repo>/pubring/*.pub) into the
// same repo dir of the user's cache when missing: dnf5 as non-root never sees root's keyring and
// fails "Signing key not found". They are public keys root already trusts; nothing is overwritten
// and root's cache is only read. Best effort: a failure leaves dnf to report it.
func SeedKeys(rootCache, userCache string) {
	keys, _ := filepath.Glob(filepath.Join(rootCache, "*", "pubring", "*.pub"))
	for _, k := range keys {
		dst := filepath.Join(userCache, filepath.Base(filepath.Dir(filepath.Dir(k))), "pubring", filepath.Base(k))
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		data, err := os.ReadFile(k) //nolint:gosec // path from a glob of root's cache
		if err != nil || os.MkdirAll(filepath.Dir(dst), 0o755) != nil {
			continue
		}
		_ = os.WriteFile(dst, data, 0o644) //nolint:gosec // public key
	}
}

// Parse reads outdated package lines and attributes each verification error to the repo named on
// the progress line before it, as a note on a `dnf` row.
func Parse(out string) []manager.Pkg {
	var pkgs []manager.Pkg
	var warns []string
	repo := ""
	failed := map[string]bool{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		switch m := pkgRE.FindStringSubmatch(line); {
		case m != nil:
			pkgs = append(pkgs, manager.Pkg{
				Name: m[1] + "." + m[2], Flags: []string{"system"}, Meta: map[string]string{"next": m[3], "info_latest": "1"},
				Note: "sudo dnf upgrade " + m[1] + " (or deckhand apply --system)",
			})
		case strings.Contains(line, "verification error"):
			failed[repo] = true
			warns = append(warns, fmt.Sprintf("repo %q: %s", repo, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ">>>"))))
		default:
			if pm := progressRE.FindStringSubmatch(line); pm != nil {
				repo = pm[1]
			}
		}
	}
	if len(warns) > 0 {
		meta := map[string]string{"degraded": "1", "failed": strconv.Itoa(len(failed))}
		pkgs = append(pkgs, manager.Pkg{Name: "dnf", Flags: []string{"system"}, Note: strings.Join(warns, "; "), Meta: meta})
	}
	return pkgs
}

func fillInstalled(ctx context.Context, pkgs []manager.Pkg) {
	args := []string{"-q", "--qf", "%{NAME}.%{ARCH}\t%{EVR}\n"}
	for _, p := range pkgs {
		if p.Name != "dnf" {
			args = append(args, p.Name)
		}
	}
	out, _ := sh.Run(ctx, "", nil, "rpm", args...)
	have := map[string]string{}
	for line := range strings.Lines(out) {
		if n, v, ok := strings.Cut(strings.TrimRight(line, "\n"), "\t"); ok {
			have[n] = v
		}
	}
	for i := range pkgs {
		pkgs[i].Version = have[pkgs[i].Name]
	}
}

// Latest reports the pending version.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	v := p.Meta["next"]
	return manager.Release{Decided: true, Outdated: v != "", Target: v, Overall: v}, nil
}

// Transaction is one `sudo dnf upgrade`, with no -y so dnf shows its summary and asks.
func (*Manager) Transaction(pending, held []string, all bool) ([]string, error) {
	argv := []string{"sudo", "dnf", "upgrade"}
	for _, h := range held {
		argv = append(argv, "--exclude="+h)
	}
	if !all {
		argv = append(argv, pending...)
	}
	return argv, nil
}

// InstalledVersion is every installed EVR of name, so a second kernel counts as a move.
func (*Manager) InstalledVersion(ctx context.Context, name string) (string, error) {
	out, err := sh.Run(ctx, "", nil, "rpm", "-q", "--qf", "%{EVR} ", name)
	return strings.TrimSpace(out), err
}

// Update is never applied row by row: Transaction upgrades.
func (*Manager) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", errors.New("dnf rows apply only in one transaction: deckhand apply --system")
}

// Lookup describes one rpm-owned tool as current: by its PATH binary (fd -> fd-find), else by package name.
func (*Manager) Lookup(ctx context.Context, name string) (manager.Pkg, bool) {
	const qf = "%{NAME}\t%{EVR}\n"
	out := ""
	if path, err := exec.LookPath(name); err == nil {
		out, _ = sh.Run(ctx, "", nil, "rpm", "-qf", "--qf", qf, path)
	}
	if out == "" {
		var err error
		if out, err = sh.Run(ctx, "", nil, "rpm", "-q", "--qf", qf, name); err != nil {
			return manager.Pkg{}, false
		}
	}
	n, v, ok := strings.Cut(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]), "\t")
	if !ok {
		return manager.Pkg{}, false
	}
	return manager.Pkg{Name: n, Version: v, Bins: []string{name}, Flags: []string{"system"}}, true
}
