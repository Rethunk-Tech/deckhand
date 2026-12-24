// Package gitclone finds fleet clones and answers the git questions managers ask of them.
package gitclone

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

// ForDeclaredModule finds a fleet clone holding rev whose go.mod, at the root or one directory
// down, declares mod: a fork keeps its upstream module path (wailsapp/wails/v3 in Rethunk-AI/wails).
func ForDeclaredModule(ctx context.Context, mod, rev string) (string, bool) {
	clones, _ := filepath.Glob(filepath.Join(GithubRoot, "*", "*"))
	for _, dir := range clones {
		if !isRepo(dir) {
			continue
		}
		mods, _ := filepath.Glob(filepath.Join(dir, "*", "go.mod"))
		for _, f := range append(mods, filepath.Join(dir, "go.mod")) {
			if declares(f, mod) {
				if IsCommit(ctx, dir, rev) {
					return dir, true
				}
				break
			}
		}
	}
	return "", false
}

func declares(gomod, mod string) bool {
	b, err := os.ReadFile(gomod) //nolint:gosec // G304: the path is a fleet clone's own go.mod
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(b)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`) == mod
		}
	}
	return false
}

// ByName finds every clone whose directory is named name, under any org or ~/Projects.
func ByName(name string) []string {
	if name == "" || strings.ContainsAny(name, "/*?[") {
		return nil
	}
	m, _ := filepath.Glob(filepath.Join(GithubRoot, "*", name))
	return slices.DeleteFunc(append(m, filepath.Join(ProjectsDir, name)), func(dir string) bool { return !isRepo(dir) })
}

// IsCommit reports whether the clone at dir holds the commit rev.
func IsCommit(ctx context.Context, dir, rev string) bool {
	_, err := Git(ctx, dir, "cat-file", "-e", rev+"^{commit}")
	return err == nil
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
