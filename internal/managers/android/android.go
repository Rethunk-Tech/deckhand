// Package android reports the Android SDK packages under ANDROID_HOME against Google's repository
// manifest. Rolling packages (platform-tools, emulator, cmdline-tools) get an upgrade target; the
// versioned side-by-side ones (build-tools;X, ndk;X, platforms;X) only note the newest available.
package android

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // Google's manifest lists sha1 only.
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

var repoBase = "https://dl.google.com/android/repository/"

const cmdlineTools = "cmdline-tools;latest"

var rolling = map[string]bool{"platform-tools": true, "emulator": true, cmdlineTools: true}

// Manager is the Android SDK manager.
type Manager struct {
	manager.Judge
	root string

	mu     sync.Mutex
	pkgs   []remote
	loaded bool
}

// New returns the manager rooted at ANDROID_HOME, ANDROID_SDK_ROOT or ~/Android/Sdk.
func New() *Manager {
	root := os.Getenv("ANDROID_HOME")
	if root == "" {
		root = os.Getenv("ANDROID_SDK_ROOT")
	}
	if root == "" {
		h, _ := os.UserHomeDir()
		root = filepath.Join(h, "Android", "Sdk")
	}
	return &Manager{root: root}
}

// NewAt returns the manager rooted at an SDK directory.
func NewAt(root string) *Manager { return &Manager{root: root} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "android" }

// Detect reports whether the SDK directory exists.
func (m *Manager) Detect() bool { st, err := os.Stat(m.root); return err == nil && st.IsDir() }

// Prefixes lists the SDK tree.
func (m *Manager) Prefixes() []string { return []string{m.root} }

// Installed walks the SDK for source.properties; the cmdline-tools row is always present so that a
// missing sdkmanager is an update, not a silence.
func (m *Manager) Installed(context.Context) ([]manager.Pkg, error) {
	var pkgs []manager.Pkg
	err := filepath.WalkDir(m.root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		f, err := os.Open(filepath.Join(path, "source.properties")) //nolint:gosec // path comes from walking the SDK root
		if err != nil {
			return nil
		}
		defer closeQuiet(f)
		rel, _ := filepath.Rel(m.root, path)
		p := manager.Pkg{Name: strings.ReplaceAll(rel, string(filepath.Separator), ";")}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if k, v, ok := strings.Cut(sc.Text(), "="); ok && strings.TrimSpace(k) == "Pkg.Revision" {
				p.Version = strings.TrimSpace(v)
			}
		}
		pkgs = append(pkgs, p)
		return filepath.SkipDir
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", m.root, err)
	}
	have := false
	for _, p := range pkgs {
		have = have || p.Name == cmdlineTools
	}
	if !have {
		pkgs = append(pkgs, manager.Pkg{Name: cmdlineTools, Version: "none", Note: "sdkmanager missing: updating this row installs it"})
	}
	return pkgs, nil
}

type remote struct {
	Path     string `xml:"path,attr"`
	Revision struct {
		Major   string `xml:"major"`
		Minor   string `xml:"minor"`
		Micro   string `xml:"micro"`
		Preview string `xml:"preview"`
	} `xml:"revision"`
	Channel struct {
		Ref string `xml:"ref,attr"`
	} `xml:"channelRef"`
	Archives []struct {
		HostOS   string `xml:"host-os"`
		Complete struct {
			Sum string `xml:"checksum"`
			URL string `xml:"url"`
		} `xml:"complete"`
	} `xml:"archives>archive"`
}

func (r remote) version() string {
	parts := []string{r.Revision.Major}
	for _, s := range []string{r.Revision.Minor, r.Revision.Micro} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ".")
}

// linux returns the checksum and url of the linux (or any-host) archive.
func (r remote) linux() (sum, url string, ok bool) {
	for _, a := range r.Archives {
		if a.HostOS == "linux" || a.HostOS == "" {
			return a.Complete.Sum, a.Complete.URL, true
		}
	}
	return "", "", false
}

// stable returns the stable-channel, non-preview packages of the manifest.
func (m *Manager) stable(ctx context.Context) ([]remote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return m.pkgs, nil
	}
	body, err := web.Text(ctx, repoBase+"repository2-3.xml")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Pkgs []remote `xml:"remotePackage"`
	}
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		return nil, fmt.Errorf("parse repository manifest: %w", err)
	}
	for _, r := range doc.Pkgs {
		if r.Channel.Ref == "channel-0" && r.Revision.Preview == "" && r.Revision.Major != "" {
			m.pkgs = append(m.pkgs, r)
		}
	}
	m.loaded = true
	return m.pkgs, nil
}

func numbers(v string) ([]int, bool) {
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

func cmp(a, b string) (int, bool) {
	x, ok1 := numbers(a)
	y, ok2 := numbers(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			if p < q {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// newest returns the highest stable package whose path satisfies match.
func newest(pkgs []remote, match func(string) bool, key func(remote) string) (best remote, ok bool) {
	for _, r := range pkgs {
		if !match(r.Path) {
			continue
		}
		if _, _, has := r.linux(); !has {
			continue
		}
		if !ok {
			best, ok = r, true
		} else if c, o := cmp(key(r), key(best)); o && c > 0 {
			best = r
		}
	}
	return best, ok
}

// Latest judges a rolling package against its manifest entry; a versioned one only notes the newest.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	fam, ver, versioned := strings.Cut(p.Name, ";")
	if fam == "system-images" {
		return manager.Release{Decided: true, Target: p.Version, Overall: p.Version}, nil
	}
	pkgs, err := m.stable(ctx)
	if err != nil {
		return manager.Release{}, err
	}
	if rolling[p.Name] {
		r, ok := newest(pkgs, func(s string) bool { return s == p.Name }, remote.version)
		if !ok {
			return manager.Release{Decided: true, Target: p.Version, Overall: p.Version}, nil
		}
		c, ok := cmp(r.version(), p.Version)
		return manager.Release{Decided: true, Outdated: p.Version == "none" || (ok && c > 0), Target: r.version(), Overall: r.version()}, nil
	}
	rel := manager.Release{Decided: true, Target: p.Version, Overall: p.Version}
	if !versioned {
		return rel, nil
	}
	key := func(r remote) string { _, v, _ := strings.Cut(r.Path, ";"); return strings.TrimPrefix(v, "android-") }
	best, ok := newest(pkgs, func(s string) bool { f, _, v := strings.Cut(s, ";"); return v && f == fam }, key)
	if c, o := cmp(key(best), strings.TrimPrefix(ver, "android-")); ok && o && c > 0 {
		_, nv, _ := strings.Cut(best.Path, ";")
		rel.Note = "newest available: " + nv + " (side by side, install by hand)"
	}
	return rel, nil
}

// Update installs cmdline-tools itself, or runs the android CLI (sdkmanager's replacement, which
// takes a/b/c names) for any other package; older cmdline-tools fall back to sdkmanager.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	if p.Name == cmdlineTools {
		return m.bootstrap(ctx)
	}
	bin := filepath.Join(m.root, "cmdline-tools", "latest", "bin")
	if tool := filepath.Join(bin, "android"); exists(tool) {
		return sh.Combined(ctx, "", nil, tool, "sdk", "--sdk="+m.root, "install", strings.ReplaceAll(p.Name, ";", "/"))
	}
	if tool := filepath.Join(bin, "sdkmanager"); exists(tool) {
		return sh.Combined(ctx, "", nil, tool, "--sdk_root="+m.root, "--install", p.Name)
	}
	return "", errors.New("the android CLI (and sdkmanager) is missing: run `deckhand apply android:cmdline-tools;latest` first")
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// bootstrap downloads the commandlinetools zip, verifies its sha1, extracts it beside the target
// and renames it into cmdline-tools/latest.
func (m *Manager) bootstrap(ctx context.Context) (string, error) {
	pkgs, err := m.stable(ctx)
	if err != nil {
		return "", err
	}
	r, ok := newest(pkgs, func(s string) bool { return s == cmdlineTools }, remote.version)
	if !ok {
		return "", errors.New("no linux commandlinetools archive in the manifest")
	}
	sum, url, _ := r.linux()
	parent := filepath.Join(m.root, "cmdline-tools")
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return "", fmt.Errorf("create %s: %w", parent, err)
	}
	tmp, err := os.MkdirTemp(parent, ".deckhand-")
	if err != nil {
		return "", fmt.Errorf("temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	zipPath := filepath.Join(tmp, "cmdline-tools.zip")
	if err := download(ctx, repoBase+url, zipPath, sum); err != nil {
		return "", err
	}
	out := filepath.Join(tmp, "out")
	if err := unzip(zipPath, out); err != nil {
		return "", err
	}
	src := filepath.Join(out, "cmdline-tools")
	latest := filepath.Join(parent, "latest")
	aside := filepath.Join(tmp, "old")
	if err := os.Rename(latest, aside); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("move aside %s: %w", latest, err)
	}
	if err := os.Rename(src, latest); err != nil {
		_ = os.Rename(aside, latest)
		return "", fmt.Errorf("install %s: %w", latest, err)
	}
	return "installed " + url + " into " + latest + "\n", nil
}

func download(ctx context.Context, url, dest, sha string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("request %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("get %s: %w", url, err)
	}
	defer closeQuiet(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("get %s: %s", url, resp.Status)
	}
	f, err := os.Create(dest) //nolint:gosec // dest is inside our temp dir
	if err != nil {
		return fmt.Errorf("create %s: %w", dest, err)
	}
	defer closeQuiet(f)
	h := sha1.New() //nolint:gosec // matches the manifest.
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		return fmt.Errorf("sha1 mismatch for %s: got %s, manifest %s", url, got, sha)
	}
	return nil
}

func unzip(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer closeQuiet(zr)
	for _, f := range zr.File {
		target := filepath.Join(dest, f.Name) //nolint:gosec // checked below.
		if rel, err := filepath.Rel(dest, target); err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("zip entry escapes the target: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return fmt.Errorf("mkdir %s: %w", target, err)
			}
			continue
		}
		if err := extract(f, target); err != nil {
			return err
		}
	}
	return nil
}

func extract(f *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(target), err)
	}
	src, err := f.Open()
	if err != nil {
		return fmt.Errorf("open %s: %w", f.Name, err)
	}
	defer closeQuiet(src)
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode()|0o200) //nolint:gosec // path checked by the caller.
	if err != nil {
		return fmt.Errorf("create %s: %w", target, err)
	}
	defer closeQuiet(dst)
	if _, err := io.Copy(dst, src); err != nil { //nolint:gosec // the zip is sha1-verified.
		return fmt.Errorf("extract %s: %w", f.Name, err)
	}
	return nil
}

func closeQuiet(c io.Closer) { _ = c.Close() }
