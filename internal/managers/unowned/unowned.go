// Package unowned reports executables in user-writable PATH dirs that no manager claims.
package unowned

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/owner"
)

// Manager is the report-only unowned scanner; the report calls Scan after every other manager has claimed.
type Manager struct {
	manager.Judge
	home string
	path string
	sdk  func() []string
}

// New returns the scanner for the calling process's PATH; sdk names the Android SDK trees to leave alone.
func New(sdk func() []string) *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{home: h, path: os.Getenv("PATH"), sdk: sdk}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "unowned" }

// Detect is always true: there is always a PATH to scan.
func (*Manager) Detect() bool { return true }

// Prefixes lists no tree.
func (*Manager) Prefixes() []string { return nil }

// Installed lists nothing: Scan does the work, with the claims in hand.
func (*Manager) Installed(context.Context) ([]manager.Pkg, error) { return nil, nil }

// skippedDir reports a PATH dir that never holds host tools: dependency shims, guard shims, SDK trees.
func (m *Manager) skippedDir(dir string) bool {
	var trees []string
	if m.sdk != nil {
		trees = m.sdk()
	}
	return slices.Contains(strings.Split(dir, string(os.PathSeparator)), "node_modules") ||
		strings.HasPrefix(dir, filepath.Join(m.home, ".claude")+string(os.PathSeparator)) ||
		manager.Under(dir, trees)
}

// Scan walks the user-writable PATH dirs. A file is skipped when claimed, a leftover (*.old, *.bak),
// under a failed manager's tree (its claims are unknown), or a link resolving into a manager's
// tree, a fleet clone, or a dir the user cannot write.
func (m *Manager) Scan(claimed map[string]bool, fence manager.Fence) []manager.Pkg {
	var pkgs []manager.Pkg
	seen := map[string]bool{}
	clones := []string{gitclone.GithubRoot, gitclone.ProjectsDir}
	for dir := range strings.SplitSeq(m.path, string(os.PathListSeparator)) {
		if dir == "" || seen[dir] || m.skippedDir(dir) || manager.Under(dir, fence.Failed) {
			continue
		}
		seen[dir] = true
		if st, err := os.Stat(dir); err != nil || !owner.Mine(st) {
			continue
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			path := filepath.Join(dir, e.Name())
			if claimed[path] || strings.HasSuffix(e.Name(), ".old") || strings.HasSuffix(e.Name(), ".bak") {
				continue
			}
			st, err := os.Stat(path)
			if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
				continue
			}
			if isScript(path) || m.resolvesAway(path, fence, clones) {
				continue
			}
			pkgs = append(pkgs, manager.Pkg{
				Name: e.Name(), Bins: []string{e.Name()}, Paths: map[string]string{e.Name(): path},
				Version: "unknown", Flags: []string{"unowned", "unresearched"}, Note: path,
			})
		}
	}
	return pkgs
}

// installDirs are home-relative install trees of tools that another row owns (Cursor's agent and
// editor CLI, LM Studio's AppImage), so a binary resolving into one is that tool's, not unowned.
var installDirs = []string{".local/share/cursor-agent", ".local/share/cursor", ".lmstudio"}

// resolvesAway reports a file whose resolved target another row, a fleet clone or a foreign dir owns.
func (m *Manager) resolvesAway(path string, fence manager.Fence, clones []string) bool {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if m.ownedInstall(target) {
		return true
	}
	return target != path && (manager.Under(target, fence.Failed) || manager.Under(target, fence.All) ||
		manager.Under(target, clones) || !owner.Mine(mustStat(filepath.Dir(target))))
}

func (m *Manager) ownedInstall(target string) bool {
	for _, d := range installDirs {
		if manager.Under(target, []string{filepath.Join(m.home, d)}) {
			return true
		}
	}
	return false
}

// isScript reports a file starting with "#!": a wrapper, not a tool. It reads two bytes and runs nothing.
func isScript(path string) bool {
	f, err := os.Open(path) //nolint:gosec // PATH entry, opened read-only
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var b [2]byte
	n, _ := f.Read(b[:])
	return n == 2 && b == [2]byte{'#', '!'}
}

// mustStat returns the info of path, or of the filesystem root when it cannot be read, which the
// user does not own.
func mustStat(path string) os.FileInfo {
	if st, err := os.Stat(path); err == nil {
		return st
	}
	st, _ := os.Stat("/")
	return st
}

// Latest is never asked: unowned rows are info.
func (*Manager) Latest(context.Context, manager.Pkg, string) (manager.Release, error) {
	return manager.Release{}, nil
}

// Update never applies: an unowned binary has no updater.
func (*Manager) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", os.ErrInvalid
}
