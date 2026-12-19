// Package gitclone finds fleet clones and answers the git questions managers ask of them.
package gitclone

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// GithubRoot holds clones named <org>/<repo>; ProjectsDir holds clones named <repo>.
var (
	GithubRoot  = "/usr/local/src/com.github"
	ProjectsDir = func() string { h, _ := os.UserHomeDir(); return filepath.Join(h, "Projects") }()
)

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// ForModule maps github.com/O/R[/sub] to its clone; a /vN suffix on the repo part is stripped.
func ForModule(mod string) (string, bool) {
	parts := strings.Split(mod, "/")
	if len(parts) < 3 || parts[0] != "github.com" {
		return "", false
	}
	dir := filepath.Join(GithubRoot, parts[1], parts[2])
	return dir, isRepo(dir)
}

// ByName finds a clone whose directory is named name, under any org or ~/Projects.
func ByName(name string) (string, bool) {
	if name == "" || strings.ContainsAny(name, "/*?[") {
		return "", false
	}
	if m, _ := filepath.Glob(filepath.Join(GithubRoot, "*", name)); len(m) > 0 && isRepo(m[0]) {
		return m[0], true
	}
	p := filepath.Join(ProjectsDir, name)
	return p, isRepo(p)
}

// Under reports the clone containing path, when path is inside one of the roots.
func Under(path string) (string, bool) {
	for _, root := range []string{GithubRoot} {
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) >= 2 {
			dir := filepath.Join(root, parts[0], parts[1])
			return dir, isRepo(dir)
		}
	}
	return "", false
}

// Git runs git in dir.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return sh.Run(ctx, dir, nil, "git", args...)
}

// DefaultBranch is the local branch origin/HEAD names, else init.defaultBranch or main when it exists.
func DefaultBranch(ctx context.Context, dir string) (string, bool) {
	if out, err := Git(ctx, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(strings.TrimSpace(out), "origin/"), true
	}
	cand := "main"
	if out, err := Git(ctx, dir, "config", "init.defaultBranch"); err == nil && strings.TrimSpace(out) != "" {
		cand = strings.TrimSpace(out)
	}
	if _, err := Git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+cand); err == nil {
		return cand, true
	}
	return "", false
}

// Tags lists the clone's tags.
func Tags(ctx context.Context, dir string) []string {
	out, err := Git(ctx, dir, "tag", "--list")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}
