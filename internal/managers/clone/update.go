package clone

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	safefs "github.com/Rethunk-Tech/go-safefs"
)

var (
	makeInstallRE = regexp.MustCompile(`(?m)^install\s*:`)
	justInstallRE = regexp.MustCompile(`(?m)^install\b`)
)

// Recipe picks the repo's own install command from its files: make install, just install, else a
// bare go install of the binary's main package.
func Recipe(dir, mainPkg, mod string) ([]string, error) {
	if b, err := os.ReadFile(filepath.Join(dir, "Makefile")); err == nil && makeInstallRE.Match(b) { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		return []string{"make", "install", "SRC_HOME=" + dir}, nil
	}
	if b, err := os.ReadFile(filepath.Join(dir, "justfile")); err == nil && justInstallRE.Match(b) { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		return []string{"just", "install"}, nil
	}
	if mainPkg != "" && mod != "" {
		rel := strings.TrimPrefix(strings.TrimPrefix(mainPkg, mod), "/")
		return []string{"go", "install", "./" + rel}, nil
	}
	return nil, fmt.Errorf("%s has no install recipe", dir)
}

// SameBuild fails when the new binary dropped a build tag or an -ldflags flag the old one carried.
// -X values are ignored: they carry the commit.
func SameBuild(old, updated *buildinfo.BuildInfo) error {
	get := func(bi *buildinfo.BuildInfo, key string) string {
		for _, s := range bi.Settings {
			if s.Key == key {
				return s.Value
			}
		}
		return ""
	}
	if a, b := get(old, "-tags"), get(updated, "-tags"); a != b {
		return fmt.Errorf("build tags changed: %q -> %q", a, b)
	}
	if a, b := ldflagSet(get(old, "-ldflags")), ldflagSet(get(updated, "-ldflags")); !slices.Equal(a, b) {
		return fmt.Errorf("ldflags changed: %v -> %v", a, b)
	}
	return nil
}

func ldflagSet(s string) []string {
	var out []string
	toks := strings.Fields(s)
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t == "-X" && i+1 < len(toks) {
			i++
			t = "-X " + strings.SplitN(toks[i], "=", 2)[0]
		} else if rest, ok := strings.CutPrefix(t, "-X"); ok {
			t = "-X " + strings.SplitN(rest, "=", 2)[0]
		}
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Update builds the default branch in a scratch worktree and replaces the claimed binary, or for a
// uv tool reinstalls from the clone. It never pulls.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	dir := p.Meta["dir"]
	branch, ok := gitclone.DefaultBranch(ctx, dir)
	if !ok {
		return "", fmt.Errorf("%s has no default branch", dir)
	}
	if p.Meta["uv"] != "" {
		return sh.Combined(ctx, "", nil, "uv", "tool", "install", "--force", fmt.Sprintf("%s @ git+file://%s@%s", p.Name, dir, branch))
	}
	scratchRoot := filepath.Join(m.home, ".cache", "deckhand", "build")
	if err := os.MkdirAll(scratchRoot, 0o750); err != nil {
		return "", fmt.Errorf("create %s: %w", scratchRoot, err)
	}
	scratch, err := os.MkdirTemp(scratchRoot, p.Name+"-")
	if err != nil {
		return "", fmt.Errorf("scratch dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	wt := filepath.Join(scratch, "src")
	if _, err := gitclone.Git(ctx, dir, "worktree", "add", "--detach", wt, branch); err != nil {
		return "", fmt.Errorf("worktree: %w", err)
	}
	defer func() { _, _ = gitclone.Git(context.WithoutCancel(ctx), dir, "worktree", "remove", "--force", wt) }()
	return m.build(ctx, p, wt, filepath.Join(scratch, "stage"))
}

func (*Manager) build(ctx context.Context, p manager.Pkg, wt, stage string) (string, error) {
	bin := filepath.Base(p.Paths[p.Bins[0]])
	var log strings.Builder
	if _, err := os.Stat(filepath.Join(wt, "package.json")); err == nil {
		out, err := sh.Combined(ctx, wt, nil, "bun", "install", "--frozen-lockfile")
		log.WriteString(out)
		if err != nil {
			return log.String(), err
		}
	}
	mod := ""
	if bi, err := buildinfo.ReadFile(p.Paths[p.Bins[0]]); err == nil {
		mod = bi.Main.Path
	}
	args, err := Recipe(wt, p.Meta["main"], mod)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(stage, "bin"), 0o750); err != nil {
		return "", fmt.Errorf("stage dir: %w", err)
	}
	env := []string{"GOBIN=" + filepath.Join(stage, "bin"), "PREFIX=" + stage, "SRC_HOME=" + p.Meta["dir"]}
	out, err := sh.Combined(ctx, wt, env, args[0], args[1:]...)
	log.WriteString(out)
	if err != nil {
		return log.String(), err
	}
	staged := filepath.Join(stage, "bin", bin)
	dest := p.Paths[p.Bins[0]]
	if err := checkStaged(dest, staged); err != nil {
		return log.String(), err
	}
	before, _ := fileHash(dest)
	if err := replace(dest, staged); err != nil {
		return log.String(), err
	}
	if after, _ := fileHash(dest); after == before {
		return log.String(), errors.New("binary at the claimed path did not change")
	}
	return log.String(), nil
}

// checkStaged requires a staged binary and, for Go, the replaced binary's build settings.
func checkStaged(dest, staged string) error {
	if _, err := os.Stat(staged); err != nil {
		return fmt.Errorf("recipe left no %s: %w", filepath.Base(staged), err)
	}
	updated, err := buildinfo.ReadFile(staged)
	if err != nil {
		return nil //nolint:nilerr // Not a Go binary: nothing to compare.
	}
	old, err := buildinfo.ReadFile(dest)
	if err != nil {
		return nil //nolint:nilerr // The old binary is gone or not Go: nothing to compare.
	}
	return SameBuild(old, updated)
}

// replace copies staged to a temp file beside dest and renames it over dest.
func replace(dest, staged string) error {
	info, err := os.Stat(staged)
	if err != nil {
		return fmt.Errorf("stat %s: %w", staged, err)
	}
	err = safefs.WriteStreamAtomic(dest, info.Mode().Perm(), func(w io.Writer) error {
		f, err := os.Open(staged) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		if err != nil {
			return fmt.Errorf("open %s: %w", staged, err)
		}
		defer func() { _ = f.Close() }()
		if _, err := io.Copy(w, f); err != nil {
			return fmt.Errorf("copy %s: %w", staged, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("replace %s: %w", dest, err)
	}
	return nil
}

// Cleanup removes the scratch builds a died run left, and the worktree each registered in its clone.
func (m *Manager) Cleanup(ctx context.Context) error {
	root := filepath.Join(m.home, ".cache", "deckhand", "build")
	ents, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", root, err)
	}
	var errs []error
	for _, e := range ents {
		scratch := filepath.Join(root, e.Name())
		repo := worktreeOwner(filepath.Join(scratch, "src", ".git"))
		if err := os.RemoveAll(scratch); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", scratch, err))
			continue
		}
		if repo != "" {
			if _, err := gitclone.Git(ctx, repo, "worktree", "prune"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// worktreeOwner reads a linked worktree's .git file ("gitdir: CLONE/.git/worktrees/NAME") and
// returns CLONE, or "" when it is not one.
func worktreeOwner(dotGit string) string {
	b, err := os.ReadFile(dotGit) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if err != nil {
		return ""
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(gitdir)))
}
