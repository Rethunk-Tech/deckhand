// Package gomgr reports and updates binaries installed with `go install`.
package gomgr

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	httpkit "github.com/Rethunk-Tech/go-httpkit"
	semverish "github.com/Rethunk-Tech/go-semverish"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// ProxyURL is the module proxy; tests point it at the real one or a fixture server.
var ProxyURL = "https://proxy.golang.org"

// maxProbe bounds the /vN major probes.
const maxProbe = 8

// Manager is the go install manager.
type Manager struct {
	cache manager.Cache
	env   sync.Map
}

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "go" }

// Detect reports whether go is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("go"); return err == nil }

// Prefixes lists the install dir.
func (m *Manager) Prefixes() []string {
	d, _ := m.binDir(context.Background())
	return []string{d}
}

// Run from / so a module's go and toolchain lines never change the host answer.
func (m *Manager) goEnv(ctx context.Context, key string) string {
	if v, ok := m.env.Load(key); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	out, err := sh.Run(ctx, "/", nil, "go", "env", key)
	if err != nil {
		out = ""
	} else {
		out = strings.TrimSpace(out)
	}
	actual, loaded := m.env.LoadOrStore(key, out)
	if s, ok := actual.(string); ok && loaded {
		return s
	}
	return out
}

func (m *Manager) binDir(ctx context.Context) (string, error) {
	if d := m.goEnv(ctx, "GOBIN"); d != "" {
		return d, nil
	}
	gp := m.goEnv(ctx, "GOPATH")
	if gp == "" {
		return "", errors.New("go env reports no GOPATH")
	}
	return filepath.Join(gp, "bin"), nil
}

// Installed reads build info from every file in GOBIN, grouped by module. A file that is not a Go
// binary is left for the unowned report.
func (m *Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	dir, err := m.binDir(ctx)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	return Group(dir, ents), nil
}

// Group builds one Pkg per module from the binaries in dir.
func Group(dir string, ents []os.DirEntry) []manager.Pkg {
	byMod := map[string]*manager.Pkg{}
	var order []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		file := filepath.Join(dir, e.Name())
		bi, err := buildinfo.ReadFile(file)
		if err != nil || bi.Main.Path == "" {
			continue
		}
		p, ok := byMod[bi.Main.Path]
		if !ok {
			p = &manager.Pkg{Name: bi.Main.Path, Version: versionOf(bi.Main.Version), Paths: map[string]string{}, Meta: map[string]string{"dir": dir}}
			byMod[bi.Main.Path] = p
			order = append(order, bi.Main.Path)
		}
		p.Version = lower(p.Version, versionOf(bi.Main.Version))
		p.Bins = append(p.Bins, e.Name())
		p.Paths[e.Name()] = file
		p.Meta["main:"+e.Name()] = bi.Path
		for _, s := range bi.Settings {
			if s.Key == "-tags" && s.Value != "" {
				p.Meta["tags:"+e.Name()] = s.Value
			}
			if s.Key == "vcs.revision" && s.Value != "" {
				p.Meta["rev"] = s.Value
			}
		}
	}
	out := make([]manager.Pkg, 0, len(order))
	for _, m := range order {
		out = append(out, *byMod[m])
	}
	return out
}

func versionOf(v string) string {
	if v == "(devel)" {
		return ""
	}
	return v
}

// lower returns the older of two binaries' versions; an unknown version wins so it is never hidden.
func lower(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	if c, ok := semverish.Compare(b, a); ok && c < 0 {
		return b
	}
	return a
}

var majorRE = regexp.MustCompile(`^(.*)/v(\d+)$`)

// splitMajor returns the module path without its /vN suffix and N (1 when absent).
func splitMajor(mod string) (base string, n int) {
	if m := majorRE.FindStringSubmatch(mod); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil && n >= 2 {
			return m[1], n
		}
	}
	return mod, 1
}

func withMajor(base string, n int) string {
	if n < 2 {
		return base
	}
	return base + "/v" + strconv.Itoa(n)
}

// escape applies the proxy's case encoding: an upper-case letter becomes ! and its lower case.
func escape(mod string) string {
	var b strings.Builder
	for _, r := range mod {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r + 'a' - 'A')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (m *Manager) private(ctx context.Context, mod string) bool {
	return module.MatchPrefixPatterns(m.goEnv(ctx, "GONOPROXY"), mod)
}

// moduleTags keeps clone tags that belong to mod: a nested module only those
// prefixed with its subdirectory (no trailing /vN), a root module only unprefixed tags.
func moduleTags(mod string, tags []string) []string {
	base, _ := splitMajor(mod)
	parts := strings.Split(base, "/")
	prefix := ""
	if len(parts) > 3 {
		prefix = strings.Join(parts[3:], "/") + "/"
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if prefix == "" {
			if strings.Contains(t, "/") {
				continue
			}
		} else {
			rest, ok := strings.CutPrefix(t, prefix)
			if !ok {
				continue
			}
			t = rest
		}
		out = append(out, t)
	}
	return out
}

// Latest lists the module's releases (and those of its next majors) and picks within ceiling.
func (m *Manager) Latest(ctx context.Context, p manager.Pkg, ceiling string) (manager.Release, error) {
	base, cur := splitMajor(p.Name)
	keepPre := manager.IsPrerelease(p.Version)
	if m.private(ctx, p.Name) {
		dir, ok := gitclone.ForModule(p.Name)
		if !ok {
			return manager.Release{Flags: []string{"untracked"}, Note: "private module with no clone"}, nil
		}
		var tags []string
		for _, t := range moduleTags(p.Name, gitclone.Tags(ctx, dir)) {
			if _, ok := semverish.Parse(t); ok && strings.HasPrefix(t, "v") && (keepPre || !manager.IsPrerelease(t)) {
				tags = append(tags, t)
			}
		}
		return manager.Pick(manager.Semver{}, tags, ceiling), nil
	}
	keepInc := strings.Contains(p.Version, "+incompatible")
	vs, err := m.cache.Get(p.Name, func() ([]string, error) {
		return m.versions(ctx, base, cur, keepPre, keepInc)
	})
	if err != nil {
		return manager.Release{}, err
	}
	return manager.Pick(manager.Semver{}, vs, ceiling), nil
}

func (*Manager) versions(ctx context.Context, base string, cur int, keepPre, keepInc bool) ([]string, error) {
	// The first next-major probe runs beside the current major's lookup: most modules stop there.
	var next []string
	var nextErr error
	probed := make(chan struct{})
	go func() {
		defer close(probed)
		next, nextErr = moduleVersions(ctx, withMajor(base, cur+1), keepPre, keepInc, false)
	}()
	vs, err := moduleVersions(ctx, withMajor(base, cur), keepPre, keepInc, true)
	<-probed
	if err != nil {
		return nil, err
	}
	for n := cur + 1; n < cur+1+maxProbe; n++ {
		more, err := next, nextErr
		if n > cur+1 {
			more, err = moduleVersions(ctx, withMajor(base, n), keepPre, keepInc, false)
		}
		if err != nil {
			if errors.Is(err, httpkit.ErrNotFound) || isGone(err) {
				break
			}
			return nil, err
		}
		if len(more) == 0 {
			break
		}
		vs = append(vs, more...)
	}
	return vs, nil
}

func isGone(err error) bool {
	var se *httpkit.StatusError
	return errors.As(err, &se) && se.Code == 410
}

// moduleVersions returns the proxy's tagged releases (retractions removed), else @latest when
// untaggedOK; a probed next major with no tag is not offered as a pseudo-version.
func moduleVersions(ctx context.Context, mod string, keepPre, keepInc, untaggedOK bool) ([]string, error) {
	list, err := web.Text(ctx, ProxyURL+"/"+escape(mod)+"/@v/list")
	if err != nil {
		return nil, err
	}
	var vs []string
	for v := range strings.FieldsSeq(list) {
		if strings.Contains(v, "+incompatible") && !keepInc {
			continue
		}
		if keepPre || !manager.IsPrerelease(v) {
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		if !untaggedOK {
			return nil, nil
		}
		var info struct{ Version string }
		if err := web.JSON(ctx, ProxyURL+"/"+escape(mod)+"/@latest", "", &info); err != nil {
			if errors.Is(err, httpkit.ErrNotFound) || isGone(err) {
				return nil, nil
			}
			return nil, err
		}
		if info.Version != "" {
			vs = append(vs, info.Version)
		}
		return vs, nil
	}
	return dropRetracted(ctx, mod, vs), nil
}

// dropRetracted removes the versions the highest release's go.mod retracts.
func dropRetracted(ctx context.Context, mod string, vs []string) []string {
	hi := ""
	for _, v := range vs {
		if hi == "" {
			hi = v
		} else if c, ok := semverish.Compare(v, hi); ok && c > 0 {
			hi = v
		}
	}
	body, err := web.Text(ctx, ProxyURL+"/"+escape(mod)+"/@v/"+escape(hi)+".mod")
	if err != nil {
		return vs
	}
	f, err := modfile.ParseLax("go.mod", []byte(body), nil)
	if err != nil {
		return vs
	}
	return slices.DeleteFunc(vs, func(v string) bool {
		for _, r := range f.Retract {
			lo, ok1 := semverish.Compare(v, r.Low)
			hiC, ok2 := semverish.Compare(v, r.High)
			if ok1 && ok2 && lo >= 0 && hiC <= 0 {
				return true
			}
		}
		return false
	})
}

// InstallPath is the main package's path with the module's /vN suffix moved to target's major.
func InstallPath(mainPkg, mod, target string) string {
	if strings.HasPrefix(mod, "gopkg.in/") {
		return mainPkg
	}
	base, _ := splitMajor(mod)
	rest := strings.TrimPrefix(mainPkg, mod)
	n := 1
	if v, ok := semverish.Parse(target); ok {
		n = max(v.Major, 1)
	}
	return withMajor(base, n) + rest
}

// installArgs is the `go install` argv for one bin, keeping the -tags its build info records.
func installArgs(p manager.Pkg, bin, spec string) []string {
	args := []string{"install"}
	if t := p.Meta["tags:"+bin]; t != "" {
		args = append(args, "-tags="+t)
	}
	return append(args, spec)
}

// Update runs `go install PKG@vX` for every bin of the row, into each bin's own directory.
func (*Manager) Update(ctx context.Context, p manager.Pkg, target string) (string, error) {
	if target == "" {
		target = "latest"
	}
	var log strings.Builder
	for _, b := range p.Bins {
		pkg := InstallPath(p.Meta["main:"+b], p.Name, target)
		out, err := sh.Combined(ctx, "", []string{"GOBIN=" + filepath.Dir(p.Paths[b])}, "go", installArgs(p, b, pkg+"@"+target)...)
		log.WriteString(out)
		if err != nil {
			return log.String(), err
		}
	}
	return log.String(), nil
}
