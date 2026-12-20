// Package appimage reports and updates AppImages through GearLever.
package appimage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	semverish "github.com/Rethunk-Tech/go-semverish"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

const app = "it.mijorus.gearlever"

// Manager is the GearLever manager.
type Manager struct {
	manager.Judge
	roots []string
	dir   string
	cache string // Where file SHA-1s are remembered; empty disables it.
}

// New returns the manager.
func New() *Manager {
	h, _ := os.UserHomeDir()
	dir, _ := tools.Dir()
	cache := ""
	if c, err := os.UserCacheDir(); err == nil {
		cache = filepath.Join(c, "deckhand", "appimage-sha1")
	}
	return &Manager{dir: dir, cache: cache, roots: []string{
		filepath.Join(h, ".local", "share", "flatpak", "app", app), filepath.Join("/var/lib/flatpak/app", app),
	}}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "appimage" }

// Detect reports whether GearLever's flatpak is installed.
func (m *Manager) Detect() bool {
	for _, r := range m.roots {
		if _, err := os.Stat(r); err == nil {
			return true
		}
	}
	return false
}

// Prefixes lists no tree: an AppImage is one file, claimed by path.
func (*Manager) Prefixes() []string { return nil }

var (
	listRE   = regexp.MustCompile(`^(.*?)\s+\[([^\]]*)\]\s+\[([^\]]*)\]\s+(/.*?)\s*$`)
	updateRE = regexp.MustCompile(`\s(/\S.*?)\s*$`)
	commitRE = regexp.MustCompile(` \([0-9a-f]{4,}\)$`)
)

// Installed parses `--list-installed`. Embedded zsync update information is checked here, the way
// GearLever does it, since `--list-updates` is the slowest call; it runs only when an AppImage's
// update source lives in GearLever's own config.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "", nil, "flatpak", "run", app, "--list-installed")
	if err != nil {
		return nil, fmt.Errorf("gearlever --list-installed: %w", err)
	}
	pkgs := Parse(out, "")
	needList := false
	var wg sync.WaitGroup
	for i := range pkgs {
		up := pkgs[i].Meta["updater"]
		if strings.Contains(up, "UpdatesNotAvailable") {
			continue
		}
		info := ""
		if strings.Contains(up, "embedded") {
			info = UpdInfo(pkgs[i].Meta["path"])
		}
		if info == "" {
			needList = true
			continue
		}
		wg.Go(func() {
			if err := m.checkEmbedded(ctx, &pkgs[i], info); err != nil {
				pkgs[i].Meta["check_error"] = err.Error()
			}
		})
	}
	wg.Wait()
	if needList {
		ups, err := sh.Run(ctx, "", nil, "flatpak", "run", app, "--list-updates")
		if err != nil {
			return nil, fmt.Errorf("gearlever --list-updates: %w", err)
		}
		for i, q := range Parse(out, ups) {
			if q.Meta["pending"] != "" {
				pkgs[i].Meta["pending"] = "1"
			}
		}
	}
	known, err := tools.LoadAppImages(m.dir)
	if err != nil {
		return nil, fmt.Errorf("appimage config: %w", err)
	}
	for i := range pkgs {
		if err := SelfUpdating(ctx, &pkgs[i], known); err != nil {
			pkgs[i].Note += ": " + err.Error()
		}
	}
	return pkgs, nil
}

// apiBase is the GitHub API root, a variable so a test can point it at a fixture server.
var apiBase = "https://api.github.com"

// SelfUpdating marks an AppImage named in known (the [appimage.NAME] config) `self`, reads its version from the binary and
// records its repo for Latest. Its version is the info.version of the build/config.yml a Wails app
// embeds, found by extracting only the binary, never by launching the AppImage.
func SelfUpdating(ctx context.Context, p *manager.Pkg, known map[string]tools.AppImage) error {
	name, _, _ := strings.Cut(p.Note, ":")
	repo := known[name].Releases
	if repo == "" {
		k := known[name]
		if len(k.Latest) == 0 {
			return nil
		}
		b, _ := json.Marshal(k.Latest)
		p.Meta["latest_cmd"] = string(b)
		if len(k.Update) == 0 {
			p.Meta["info_latest"] = "1"
			p.Note = name + ": no GearLever update source; latest from tools.toml"
			return nil
		}
		u, _ := json.Marshal(k.Update)
		p.Meta["update_cmd"] = string(u)
		p.Flags = slices.DeleteFunc(p.Flags, func(f string) bool { return f == "untracked" })
		p.Note = name + ": updated by tools.toml"
		return nil
	}
	p.Flags = append(slices.DeleteFunc(p.Flags, func(f string) bool { return f == "untracked" }), "self")
	p.Meta["repo"], p.Meta["info_latest"] = repo, "1"
	p.Note = name + ": updates itself from " + repo + " releases"
	v, err := embeddedVersion(ctx, p.Meta["path"], name)
	p.Version = v
	return err
}

func embeddedVersion(ctx context.Context, path, product string) (string, error) {
	dir, err := os.MkdirTemp("", "deckhand-appimage-")
	if err != nil {
		return "", fmt.Errorf("version: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// --appimage-extract is the AppImage runtime unpacking files; it never starts the app.
	if _, err := sh.Run(ctx, dir, nil, path, "--appimage-extract", "usr/bin/*"); err != nil {
		return "", fmt.Errorf("version: %w", err)
	}
	bins, _ := filepath.Glob(filepath.Join(dir, "squashfs-root", "usr", "bin", "*"))
	for _, b := range bins {
		data, err := os.ReadFile(b) //nolint:gosec // G304: a glob under our own temp dir
		if err != nil {
			continue
		}
		if v := EmbeddedVersion(data, product); v != "" {
			return v, nil
		}
	}
	return "", errors.New("version: no embedded build/config.yml")
}

// EmbeddedVersion reads info.version from the build/config.yml a Wails binary embeds, found by its
// productName line.
func EmbeddedVersion(bin []byte, product string) string {
	re := regexp.MustCompile(`(?s)productName:\s*"` + regexp.QuoteMeta(product) + `".{0,600}?\n\s+version:\s*"([^"]+)"`)
	if m := re.FindSubmatch(bin); m != nil {
		return string(m[1])
	}
	return ""
}

// Parse keys each row by its path, since GearLever renames an entry on update (the name rides in
// Note). It reads rows by their bracketed fields and trailing path, since names carry spaces,
// parentheses and non-ASCII.
func Parse(installed, updates string) []manager.Pkg {
	pending := map[string]bool{}
	for line := range strings.Lines(updates) {
		if m := updateRE.FindStringSubmatch(strings.TrimRight(line, "\n")); m != nil && strings.Contains(line, "Update available") {
			pending[m[1]] = true
		}
	}
	var pkgs []manager.Pkg
	for line := range strings.Lines(installed) {
		m := listRE.FindStringSubmatch(strings.TrimRight(line, "\n"))
		if m == nil {
			continue
		}
		ver := m[2]
		if ver == "Not specified" {
			ver = ""
		}
		base := filepath.Base(m[4])
		p := manager.Pkg{
			Name: m[4], Note: commitRE.ReplaceAllString(m[1], ""), Version: ver, Bins: []string{base},
			Paths: map[string]string{base: m[4]}, Meta: map[string]string{"path": m[4], "updater": m[3]},
		}
		if strings.Contains(m[3], "UpdatesNotAvailable") {
			p.Flags = append(p.Flags, "untracked")
			p.Note += ": GearLever has no update source"
		}
		if pending[m[4]] {
			p.Meta["pending"] = "1"
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// Latest knows only that an update is available: the version stays unknown.
func (*Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	if repo := p.Meta["repo"]; repo != "" {
		var rel struct {
			Tag string `json:"tag_name"`
		}
		if err := web.JSONAuth(ctx, apiBase+"/repos/"+repo+"/releases/latest", "application/vnd.github+json", web.GitHubAuth(ctx), &rel); err != nil {
			return manager.Release{}, fmt.Errorf("%s latest: %w", repo, err)
		}
		latest := strings.TrimPrefix(rel.Tag, "v")
		c, ok := semverish.Compare(latest, p.Version)
		return manager.Release{Decided: true, Outdated: ok && c > 0, Target: latest, Overall: latest}, nil
	}
	if c := p.Meta["latest_cmd"]; c != "" {
		return latestFromCommand(ctx, c, p.Version)
	}
	if e := p.Meta["check_error"]; e != "" {
		return manager.Release{}, errors.New(e)
	}
	if p.Meta["pending"] != "" {
		next := p.Meta["next"]
		if next == "" {
			next = "available"
		}
		return manager.Release{Decided: true, Outdated: true, Target: next, Overall: next}, nil
	}
	if v := p.Meta["zsync_version"]; v != "" {
		return manager.Release{Decided: true, Target: v, Overall: v}, nil
	}
	return manager.Release{Decided: true}, nil
}

// Update runs the tools.toml update command when the entry has one, else `gearlever --update PATH
// --yes`, which skips a running app.
func (*Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	if c := p.Meta["update_cmd"]; c != "" {
		var argv []string
		if err := json.Unmarshal([]byte(c), &argv); err != nil || len(argv) == 0 {
			return "", fmt.Errorf("appimage update command: %q", c)
		}
		return sh.Combined(ctx, "", []string{"APPIMAGE=" + p.Meta["path"]}, argv[0], argv[1:]...)
	}
	out, err := sh.Combined(ctx, "", nil, "flatpak", "run", app, "--update", p.Meta["path"], "--yes")
	if err == nil && Running(out) {
		return out, manager.ErrSkipped
	}
	return out, err
}

var runningRE = regexp.MustCompile(`(?i)\brunning\b`)

// Running reports GearLever's refusal to replace an AppImage that is in use.
func Running(out string) bool { return runningRE.MatchString(out) }

var versionRE = regexp.MustCompile(`\d+(?:\.\d+)+`)

// latestFromCommand runs a tools.toml latest command and takes the last version it prints.
func latestFromCommand(ctx context.Context, cmdJSON, installed string) (manager.Release, error) {
	var cmd []string
	if err := json.Unmarshal([]byte(cmdJSON), &cmd); err != nil || len(cmd) == 0 {
		return manager.Release{}, fmt.Errorf("appimage latest command: %q", cmdJSON)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := sh.Run(cctx, "", nil, cmd[0], cmd[1:]...)
	if err != nil {
		return manager.Release{}, fmt.Errorf("appimage latest: %w", err)
	}
	vs := versionRE.FindAllString(out, -1)
	if len(vs) == 0 {
		return manager.Release{}, fmt.Errorf("appimage latest printed no version: %q", strings.TrimSpace(out))
	}
	v := vs[len(vs)-1]
	c, ok := semverish.Compare(v, installed)
	return manager.Release{Decided: true, Outdated: ok && c > 0, Target: v, Overall: v}, nil
}
