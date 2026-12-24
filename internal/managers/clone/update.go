package clone

import (
	"cmp"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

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
// home is the canonical clone path: a make command-line variable beats the environment, so the
// recipe must get it here or bake the scratch worktree into the binary.
func Recipe(dir, home, mainPkg, mod string) ([]string, error) {
	if b, err := os.ReadFile(filepath.Join(dir, "Makefile")); err == nil && makeInstallRE.Match(b) { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		return []string{"make", "install", "SRC_HOME=" + home}, nil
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

// config is a repo's .deckhand.toml, for the rare repo that cannot take the standard shape.
type config struct {
	Version  []string `toml:"version"`  // arguments after the binary that print its version; default --version
	Recipe   []string `toml:"recipe"`   // install command, replacing make, just and go install
	Generate []string `toml:"generate"` // command run in the worktree before the recipe
	Prefix   string   `toml:"prefix"`   // env var that receives the staging dir; default PREFIX for non-Go repos
}

func (c config) versionArgs() []string {
	if len(c.Version) > 0 {
		return c.Version
	}
	return []string{"--version"}
}

// loadConfig reads .deckhand.toml from the branch being built, never the working tree. A branch
// without the file has the zero config.
func loadConfig(ctx context.Context, dir, branch string) (config, error) {
	var c config
	_, err := gitclone.Git(ctx, dir, "cat-file", "-e", branch+":.deckhand.toml")
	if err != nil {
		return c, nil //nolint:nilerr // No file on the branch: nothing overrides.
	}
	body, err := gitclone.Git(ctx, dir, "show", branch+":.deckhand.toml")
	if err != nil {
		return c, fmt.Errorf("read .deckhand.toml: %w", err)
	}
	if err := toml.Unmarshal([]byte(body), &c); err != nil {
		return c, fmt.Errorf("parse .deckhand.toml: %w", err)
	}
	return c, nil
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
		if e := p.Meta["with_error"]; e != "" {
			return "", errors.New(e)
		}
		return sh.Combined(ctx, "", nil, "uv", uvInstallArgs(p, dir, branch)...)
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
	cfg, err := loadConfig(ctx, dir, branch)
	if err != nil {
		return "", err
	}
	var log strings.Builder
	for _, b := range p.Bins {
		one := p
		one.Bins = []string{b}
		one.Meta = maps.Clone(p.Meta)
		if main, ok := p.Meta["main:"+b]; ok {
			one.Meta["main"] = main
		}
		out, err := m.build(ctx, one, cfg, wt, filepath.Join(scratch, "stage", b))
		log.WriteString(out)
		if err != nil {
			return log.String(), err
		}
	}
	return log.String(), nil
}

// uvInstallArgs reinstalls a clone tool pinned to the branch, keeping the receipt's python, extras
// and extra requirements (Meta python, extras, with).
func uvInstallArgs(p manager.Pkg, dir, branch string) []string {
	args := []string{"tool", "install", "--force"}
	if py := p.Meta["python"]; py != "" {
		args = append(args, "--python", py)
	}
	for w := range strings.SplitSeq(p.Meta["with"], "\n") {
		if w != "" {
			args = append(args, "--with", w)
		}
	}
	name := p.Name
	if ex := p.Meta["extras"]; ex != "" {
		name += "[" + ex + "]"
	}
	req := fmt.Sprintf("%s @ git+file://%s@%s", name, dir, branch)
	if sub := p.Meta["subdirectory"]; sub != "" {
		req += "#subdirectory=" + sub
	}
	return append(args, req)
}

func (*Manager) build(ctx context.Context, p manager.Pkg, cfg config, wt, stage string) (string, error) {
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
	args := cfg.Recipe
	if len(args) == 0 {
		var err error
		if args, err = Recipe(wt, p.Meta["dir"], p.Meta["main"], mod); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Join(stage, "bin"), 0o750); err != nil {
		return "", fmt.Errorf("stage dir: %w", err)
	}
	// GOBIN is the bin dir; PREFIX is the root, and a Go repo's own installer (rgit-install) reads it
	// as the bin dir, so only a repo without go.mod gets it.
	env := []string{"SRC_HOME=" + p.Meta["dir"]}
	if _, err := os.Stat(filepath.Join(wt, "go.mod")); err == nil {
		env = append(env, "GOBIN="+filepath.Join(stage, "bin"))
		if cfg.Prefix != "" {
			env = append(env, cfg.Prefix+"="+stage)
		}
	} else {
		env = append(env, cmp.Or(cfg.Prefix, "PREFIX")+"="+stage)
	}
	if len(cfg.Generate) > 0 {
		out, err := sh.Combined(ctx, wt, env, cfg.Generate[0], cfg.Generate[1:]...)
		log.WriteString(out)
		if err != nil {
			return log.String(), err
		}
	}
	out, err := sh.Combined(ctx, wt, env, args[0], args[1:]...)
	log.WriteString(out)
	if err != nil {
		return log.String(), err
	}
	staged := filepath.Join(stage, "bin", bin)
	dest := p.Paths[p.Bins[0]]
	head, err := gitclone.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return log.String(), err
	}
	if err := checkStaged(ctx, dest, staged, strings.TrimSpace(head), cfg.versionArgs()); err != nil {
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

// checkStaged requires a staged binary. A Go one keeps the replaced binary's build settings; any
// other must print the new commit from its version command.
func checkStaged(ctx context.Context, dest, staged, head string, versionArgs []string) error {
	if _, err := os.Stat(staged); err != nil {
		return fmt.Errorf("recipe left no %s: %w", filepath.Base(staged), err)
	}
	updated, err := buildinfo.ReadFile(staged)
	if err != nil {
		vctx, cancel := context.WithTimeout(ctx, versionTimeout)
		defer cancel()
		out, err := sh.Run(vctx, "", nil, staged, versionArgs...)
		if err != nil {
			return fmt.Errorf("staged %s version: %w", filepath.Base(staged), err)
		}
		first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
		if rev := LastSHA(first); rev == "" || !sameCommit(head, rev) {
			return fmt.Errorf("staged %s reports %q, not commit %s", filepath.Base(staged), first, short(head))
		}
		return nil
	}
	old, err := buildinfo.ReadFile(dest)
	if err != nil {
		return nil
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
