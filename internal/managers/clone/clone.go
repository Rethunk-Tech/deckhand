// Package clone reports and updates tools built from a local fleet clone.
package clone

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

const (
	versionTimeout = 10 * time.Second
	shortLen       = 12
)

// Manager is the local-clone manager.
type Manager struct {
	manager.Judge
	home string
	path string
}

// New returns the manager for the calling process's PATH.
func New() *Manager {
	h, _ := os.UserHomeDir()
	return &Manager{home: h, path: os.Getenv("PATH")}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "clone" }

// Detect reports whether any clone root exists.
func (*Manager) Detect() bool {
	_, err := os.Stat(gitclone.GithubRoot)
	return err == nil
}

// Prefixes lists no tree: a clone claims files, not directories.
func (*Manager) Prefixes() []string { return nil }

var shaRE = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)

// LastSHA returns the last 7-40 character hex run on the line.
func LastSHA(line string) string {
	all := shaRE.FindAllString(line, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

func isELF(path string) bool {
	f, err := os.Open(path) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var magic [4]byte
	n, _ := f.Read(magic[:])
	return n == 4 && bytes.Equal(magic[:], []byte("\x7fELF"))
}

// Installed lists clone-built binaries in user PATH dirs and uv tools installed from a clone.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	var pkgs []manager.Pkg
	seen := map[string]bool{}
	for dir := range strings.SplitSeq(m.path, string(os.PathListSeparator)) {
		if dir == "" || seen[dir] || !strings.HasPrefix(dir, m.home+string(os.PathSeparator)) {
			continue
		}
		seen[dir] = true
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if p, ok := m.binary(ctx, filepath.Join(dir, e.Name())); ok {
				pkgs = append(pkgs, p)
			}
		}
	}
	return append(groupByClone(pkgs), m.uvTools()...), nil
}

// groupByClone folds binaries built from one clone commit into a single package named after the
// clone, keeping each binary's main package in Meta "main:BIN" for Update.
func groupByClone(pkgs []manager.Pkg) []manager.Pkg {
	var out []manager.Pkg
	at := map[string]int{}
	for _, p := range pkgs {
		key := p.Meta["dir"] + "\x00" + p.Meta["rev"] + "\x00" + p.Meta["modified"]
		i, ok := at[key]
		if !ok {
			at[key] = len(out)
			out = append(out, p)
			continue
		}
		g := out[i]
		if len(g.Bins) == 1 {
			g.Name = filepath.Base(g.Meta["dir"])
			g.Meta["main:"+g.Bins[0]] = g.Meta["main"]
		}
		g.Bins = append(g.Bins, p.Bins...)
		maps.Copy(g.Paths, p.Paths)
		g.Meta["main:"+p.Bins[0]] = p.Meta["main"]
		out[i] = g
	}
	return out
}

// binary claims a regular ELF file whose Go module or name maps to a fleet clone.
func (*Manager) binary(ctx context.Context, file string) (manager.Pkg, bool) {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 || !isELF(file) {
		return manager.Pkg{}, false
	}
	name := filepath.Base(file)
	p := manager.Pkg{Name: name, Bins: []string{name}, Paths: map[string]string{name: file}, Meta: map[string]string{"bin": file}}
	if bi, err := buildinfo.ReadFile(file); err == nil {
		rev, modified := "", ""
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
		dir, ok := gitclone.ForModule(bi.Main.Path)
		if !ok && rev != "" {
			dir, ok = gitclone.ForDeclaredModule(ctx, bi.Main.Path, rev)
		}
		if !ok || rev == "" {
			return manager.Pkg{}, false
		}
		p.Version, p.Meta["rev"], p.Meta["modified"], p.Meta["dir"], p.Meta["main"] = short(rev), rev, modified, dir, bi.Path
		p.Meta["go"] = "1"
		return p, true
	}
	dirs := gitclone.ByName(name)
	for _, dir := range dirs {
		// Clones of one name are told apart by which of them holds the commit the binary prints.
		if rev := printedRev(ctx, file, dir); rev != "" && (len(dirs) == 1 || gitclone.IsCommit(ctx, dir, rev)) {
			p.Version, p.Meta["rev"], p.Meta["dir"] = short(rev), rev, dir
			return p, true
		}
	}
	return manager.Pkg{}, false
}

// printedRev is the commit file prints when asked for its version the way the clone at dir says.
func printedRev(ctx context.Context, file, dir string) string {
	vctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	versionArgs := []string{"--version"}
	if br, ok := gitclone.DefaultBranch(ctx, dir); ok {
		if cfg, err := loadConfig(ctx, dir, br); err == nil {
			versionArgs = cfg.versionArgs()
		}
	}
	out, err := sh.Run(vctx, "", nil, file, versionArgs...)
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return LastSHA(first)
}

func short(rev string) string {
	if len(rev) > shortLen {
		return rev[:shortLen]
	}
	return rev
}

type uvReceipt struct {
	Tool struct {
		Requirements []map[string]any `toml:"requirements"`
		Python       string           `toml:"python"`
		Entrypoints  []struct {
			Name        string `toml:"name"`
			InstallPath string `toml:"install-path"`
		} `toml:"entrypoints"`
	} `toml:"tool"`
}

// uvTools finds uv tools whose requirement is a git+file clone and reads the installed commit from
// the dist-info's direct_url.json.
func (*Manager) uvTools() []manager.Pkg {
	var pkgs []manager.Pkg
	recs, _ := filepath.Glob(filepath.Join(manager.UVToolDir(), "*", "uv-receipt.toml"))
	for _, rec := range recs {
		b, err := os.ReadFile(rec) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		if err != nil {
			continue
		}
		var r uvReceipt
		if toml.Unmarshal(b, &r) != nil || len(r.Tool.Requirements) == 0 {
			continue
		}
		req := r.Tool.Requirements[0]
		git, _ := req["git"].(string)
		dir, ok := strings.CutPrefix(git, "file://")
		if !ok {
			continue
		}
		// uv writes file://DIR?subdirectory=SUB&rev=BRANCH.
		dir, query, _ := strings.Cut(dir, "?")
		params, err := url.ParseQuery(query)
		if err != nil {
			continue
		}
		urls, _ := filepath.Glob(filepath.Join(filepath.Dir(rec), "lib", "python*", "site-packages", "*.dist-info", "direct_url.json"))
		commit := ""
		for _, u := range urls {
			var d struct {
				VCS struct {
					Commit string `json:"commit_id"`
				} `json:"vcs_info"`
			}
			if b, err := os.ReadFile(u); err == nil && json.Unmarshal(b, &d) == nil && d.VCS.Commit != "" { //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
				commit = d.VCS.Commit
			}
		}
		if commit == "" {
			continue
		}
		name, _ := req["name"].(string)
		p := manager.Pkg{
			Name: name, Version: short(commit), Paths: map[string]string{},
			Meta: map[string]string{"rev": commit, "dir": dir, "uv": "1", "subdirectory": params.Get("subdirectory")},
		}
		var extras []string
		list, _ := req["extras"].([]any)
		for _, e := range list {
			extras = append(extras, fmt.Sprint(e))
		}
		p.Meta["python"], p.Meta["extras"] = r.Tool.Python, strings.Join(extras, ",")
		var with []string
		for _, w := range r.Tool.Requirements[1:] {
			s, err := manager.UVRequirement(w)
			if err != nil {
				p.Meta["with_error"] = err.Error()
				continue
			}
			with = append(with, s)
		}
		p.Meta["with"] = strings.Join(with, "\n")
		for _, e := range r.Tool.Entrypoints {
			p.Bins = append(p.Bins, e.Name)
			p.Paths[e.Name] = e.InstallPath
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// Latest judges the installed commit against the clone's default branch.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	dir, rev := p.Meta["dir"], p.Meta["rev"]
	branch, ok := gitclone.DefaultBranch(ctx, dir)
	if !ok {
		return manager.Release{Flags: []string{"untracked"}, Note: "clone has no default branch"}, nil
	}
	headOut, err := gitclone.Git(ctx, dir, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return manager.Release{}, fmt.Errorf("resolve %s in %s: %w", branch, dir, err)
	}
	head := strings.TrimSpace(headOut)
	rel := manager.Release{Decided: true, Target: short(head), Overall: short(head)}
	dirty := p.Meta["modified"] == "true"
	known := gitclone.IsCommit(ctx, dir, rev)
	switch {
	case !known:
		rel.Outdated, rel.Note = true, "installed commit unknown to the clone"
	case sameCommit(head, rev):
		if dirty {
			rel.Flags = append(rel.Flags, "ahead")
		}
	case ancestor(ctx, dir, rev, head):
		rel.Outdated = dirty || buildInputsChanged(ctx, dir, rev, head)
	case deliberateBranch(ctx, dir, rev, branch):
		if b, tip := builtBranch(ctx, dir, rev, branch); b != "" {
			rel.Target, rel.Overall = short(tip), short(tip)
			if !sameCommit(tip, rev) {
				rel.Flags, rel.Note = append(rel.Flags, "branch-build"), "built from branch "+b
			}
		} else {
			rel.Flags = append(rel.Flags, "branch-build")
		}
	case ancestor(ctx, dir, head, rev):
		rel.Flags = append(rel.Flags, "ahead")
	default:
		rel.Outdated = true
	}
	if rel.Outdated && m.service(dir, p) != "" {
		rel.Flags = append(rel.Flags, "service")
		rel.Note = m.service(dir, p)
	}
	return rel, nil
}

func sameCommit(a, b string) bool { return strings.HasPrefix(a, b) || strings.HasPrefix(b, a) }

// ancestor reports whether a is an ancestor of (or equal to) b.
func ancestor(ctx context.Context, dir, a, b string) bool {
	_, err := gitclone.Git(ctx, dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// deliberateBranch reports whether rev is reachable from a local branch other than the default, or
// from any worktree's HEAD.
func deliberateBranch(ctx context.Context, dir, rev, def string) bool {
	if out, err := gitclone.Git(ctx, dir, "branch", "--contains", rev, "--format=%(refname:short)"); err == nil {
		for b := range strings.FieldsSeq(out) {
			if b != def {
				return true
			}
		}
	}
	out, err := gitclone.Git(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		if h, ok := strings.CutPrefix(line, "HEAD "); ok && ancestor(ctx, dir, rev, strings.TrimSpace(h)) {
			return true
		}
	}
	return false
}

// builtBranch names the local non-default branch a build came from and its tip: the branch whose
// tip is rev, else the one with the fewest commits past rev. It is empty when only a worktree HEAD
// reaches rev.
func builtBranch(ctx context.Context, dir, rev, def string) (name, tip string) {
	out, err := gitclone.Git(ctx, dir, "branch", "--contains", rev, "--format=%(refname:short) %(objectname)")
	if err != nil {
		return "", ""
	}
	best := -1
	for line := range strings.Lines(out) {
		b, oid, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || b == def {
			continue
		}
		if sameCommit(oid, rev) {
			return b, oid
		}
		n := 1 << 30
		if c, err := gitclone.Git(ctx, dir, "rev-list", "--count", rev+".."+oid); err == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(c)); err == nil {
				n = v
			}
		}
		if best < 0 || n < best {
			best, name, tip = n, b, oid
		}
	}
	return name, tip
}

// buildInputsChanged reports whether the commits between from and to touch a file the build reads.
func buildInputsChanged(ctx context.Context, dir, from, to string) bool {
	out, err := gitclone.Git(ctx, dir, "diff", "--name-only", from, to)
	if err != nil {
		return true
	}
	lang := language(dir)
	return slices.ContainsFunc(strings.Fields(out), func(f string) bool { return IsBuildInput(lang, f) })
}

func language(dir string) string {
	for _, c := range []struct{ file, lang string }{
		{"go.mod", "go"}, {"Cargo.toml", "rust"}, {"package.json", "node"}, {"pyproject.toml", "python"},
	} {
		if _, err := os.Stat(filepath.Join(dir, c.file)); err == nil {
			return c.lang
		}
	}
	return ""
}

// IsBuildInput reports whether a changed file can alter the built binary of a repo in lang.
func IsBuildInput(lang, file string) bool {
	if strings.HasSuffix(file, "_test.go") || strings.HasPrefix(file, "testdata/") || strings.Contains(file, "/testdata/") ||
		strings.HasPrefix(file, "tests/") || strings.HasPrefix(file, "docs/") {
		return false
	}
	root := !strings.Contains(file, "/")
	if root && strings.HasSuffix(file, ".md") {
		return false
	}
	base := filepath.Base(file)
	switch lang {
	case "go", "rust":
		return true
	case "node":
		return base == "package.json" || strings.HasPrefix(base, "bun.lock") || strings.HasSuffix(base, "-lock.json") ||
			strings.HasPrefix(file, "src/") || strings.HasPrefix(file, "cmd/") || base == "Makefile" || base == "justfile"
	case "python":
		return base == "pyproject.toml" || base == "uv.lock" || (strings.HasSuffix(file, ".py") && !strings.HasPrefix(base, "test_")) ||
			base == "Makefile" || base == "justfile"
	}
	return strings.HasPrefix(file, "cmd/") || base == "Makefile" || base == "justfile"
}

// execProgram is the program path of a unit's ExecStart line, else "".
func (m *Manager) execProgram(line string) string {
	cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
	if !ok {
		return ""
	}
	f := strings.Fields(strings.TrimLeft(cmd, "-@:+! "))
	// Step over a wrapper (env, a shell's -c, exec) to the program it starts.
	for len(f) > 0 {
		word := strings.Trim(f[0], `"'`)
		switch filepath.Base(word) {
		case "env", "sh", "bash", "exec":
		default:
			if !strings.HasPrefix(word, "-") && !strings.Contains(word, "=") {
				return strings.Replace(word, "%h", m.home, 1)
			}
		}
		f = f[1:]
	}
	return ""
}

// service names the deploy script or user unit that makes a binary swap insufficient, else "".
func (m *Manager) service(dir string, p manager.Pkg) string {
	if _, err := os.Stat(filepath.Join(dir, "scripts", "deploy.sh")); err == nil {
		return "run " + filepath.Join(dir, "scripts", "deploy.sh") + " (a service: units and helper scripts go stale otherwise)"
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	units, _ := filepath.Glob(filepath.Join(cfg, "systemd", "user", "*.service"))
	for _, u := range units {
		b, err := os.ReadFile(u) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
		if err != nil {
			continue
		}
		for _, bin := range p.Paths {
			for line := range strings.Lines(string(b)) {
				if m.execProgram(line) == bin {
					return "runs as " + filepath.Base(u) + "; deploy it instead of swapping the binary"
				}
			}
		}
	}
	return ""
}
