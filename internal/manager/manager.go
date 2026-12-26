// Package manager defines what one package manager must answer for the report,
// and the shared version helpers every manager uses.
package manager

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"

	semverish "github.com/Rethunk-Tech/go-semverish"
)

// Pkg is one installed tool as a manager records it.
type Pkg struct {
	Name    string
	Version string // Empty when the manager cannot tell.
	Bins    []string
	// Paths maps each bin to the absolute path the manager installed it at.
	Paths map[string]string
	// Meta carries manager-private facts (module path, clone dir, receipt). The report adds
	// "hold_max" when a hold caps the tool, for Update to honour.
	Meta map[string]string
	// Flags are annotations the manager already knows (ghost, untracked, service).
	Flags []string
	// Note is a human line printed beside the row (a repair command, a reason).
	Note string
}

// Release is what Latest knows about a package.
type Release struct {
	// Target is the highest release at or below the ceiling; Overall the highest release at all.
	Target, Overall string
	// Decided is set by a manager that judges outdatedness itself (no orderable pair); Outdated
	// is then its verdict and Target/Overall are only display values.
	Decided, Outdated bool
	// Major marks a Decided outdated verdict that crosses the installed major: it needs --major.
	Major bool
	Flags []string
	Note  string
}

// Manager is one source of installed tools.
type Manager interface {
	ID() string
	// Detect reports whether the manager's binary or home exists; it never errors.
	Detect() bool
	Installed(ctx context.Context) ([]Pkg, error)
	// Latest returns the highest release at or below ceiling ("" means none) and the overall highest.
	Latest(ctx context.Context, p Pkg, ceiling string) (Release, error)
	// Update installs target (empty means latest) and returns the combined command output.
	Update(ctx context.Context, p Pkg, target string) (string, error)
	// Prefixes lists directory trees the manager owns, so no other claims them.
	Prefixes() []string
}

// Orderer is implemented by a manager whose versions are not semver-shaped.
type Orderer interface {
	Compare(a, b string) (c int, ok bool)
	// Ceiling returns the highest version within the major of cur.
	Ceiling(cur string) (string, bool)
}

// Semver orders by go-semverish and takes Cargo's major rule: the first non-zero component.
type Semver struct{}

// Compare orders two semver-shaped versions; ok is false when either does not parse.
func (Semver) Compare(a, b string) (int, bool) { return semverish.Compare(a, b) }

// Ceiling returns the highest version in cur's major.
func (Semver) Ceiling(cur string) (string, bool) {
	v, ok := semverish.Parse(cur)
	if !ok {
		return "", false
	}
	const top = "999999"
	switch {
	case v.Major > 0:
		return semverMajorCeiling(v.Major), true
	case v.Minor > 0:
		return "0." + strconv.Itoa(v.Minor) + "." + top, true
	default:
		return "0.0." + strconv.Itoa(v.Patch), true
	}
}

func semverMajorCeiling(major int) string { return strconv.Itoa(major) + ".999999.999999" }

// Pick returns the highest of versions at or below ceiling ("" means none) and the overall highest,
// under ord. Versions ord cannot order are ignored.
func Pick(ord Orderer, versions []string, ceiling string) Release {
	var r Release
	for _, v := range versions {
		if _, ok := ord.Compare(v, v); !ok {
			continue
		}
		if r.Overall == "" {
			r.Overall = v
		} else if c, ok := ord.Compare(v, r.Overall); ok && c > 0 {
			r.Overall = v
		}
		if ceiling != "" {
			if c, ok := ord.Compare(v, ceiling); !ok || c > 0 {
				continue
			}
		}
		if r.Target == "" {
			r.Target = v
		} else if c, ok := ord.Compare(v, r.Target); ok && c > 0 {
			r.Target = v
		}
	}
	return r
}

// IsPrerelease reports whether v carries a semver prerelease. A Go pseudo-version is not one.
func IsPrerelease(v string) bool {
	p, ok := semverish.Parse(v)
	return ok && p.Pre != "" && !IsPseudo(v)
}

// IsPseudo reports a Go pseudo-version (…-0.20260101000000-abcdef123456).
func IsPseudo(v string) bool {
	p, ok := semverish.Parse(v)
	if !ok || p.Pre == "" {
		return false
	}
	return pseudoRE.MatchString(p.Pre)
}

var pseudoRE = regexp.MustCompile(`(^|\.)(0\.)?\d{14}-[0-9a-f]{12}$`)

// Cache memoises one lookup per key, so Latest asked twice for a package fetches once. Callers of
// one key wait for its fetch; different keys fetch concurrently.
type Cache struct {
	mu sync.Mutex
	m  map[string]*entry
}

type entry struct {
	done chan struct{}
	v    []string
	err  error
}

// Get returns the cached value for key or stores what fetch returns; a failed fetch is not cached.
func (c *Cache) Get(key string, fetch func() ([]string, error)) ([]string, error) {
	c.mu.Lock()
	if e, ok := c.m[key]; ok {
		c.mu.Unlock()
		<-e.done
		if e.err == nil {
			return e.v, nil
		}
		return c.Get(key, fetch)
	}
	if c.m == nil {
		c.m = map[string]*entry{}
	}
	e := &entry{done: make(chan struct{})}
	c.m[key] = e
	c.mu.Unlock()
	defer close(e.done)
	e.v, e.err = fetch()
	if e.err != nil {
		c.mu.Lock()
		delete(c.m, key)
		c.mu.Unlock()
		return nil, e.err
	}
	return e.v, nil
}

// Judge is embedded by a manager that decides outdatedness itself, with no orderable pair.
type Judge struct{}

// Compare finds no order.
func (Judge) Compare(string, string) (int, bool) { return 0, false }

// Ceiling places no ceiling.
func (Judge) Ceiling(string) (string, bool) { return "", true }

// Fence tells a Scanner which trees other managers own. Failed holds the prefixes of managers
// whose Installed failed: nothing under them is reported, since their claims are unknown.
type Fence struct{ Failed, All []string }

// Under reports whether path is inside any of trees.
func Under(path string, trees []string) bool {
	for _, t := range trees {
		if t != "" && (path == t || strings.HasPrefix(path, strings.TrimRight(t, "/")+"/")) {
			return true
		}
	}
	return false
}

// Scanner is implemented by the manager that reports what no other claimed (unowned).
type Scanner interface {
	Scan(claimed map[string]bool, fence Fence) []Pkg
}

// Looker is implemented by a manager that can describe one named tool on demand.
type Looker interface {
	Lookup(ctx context.Context, name string) (Pkg, bool)
}

// WithinMax reports whether latest may be offered under the row's hold ceiling ("hold_max" in
// Meta): an unparseable pair is not blocked.
func WithinMax(p Pkg, latest string) bool {
	ceil := p.Meta["hold_max"]
	if ceil == "" {
		return true
	}
	c, ok := semverish.Compare(latest, ceil)
	return !ok || c <= 0
}

// ErrSkipped marks an Update that deliberately did nothing (a running AppImage): not a failure.
var ErrSkipped = errors.New("skipped: running")

// Pinner is implemented by a manager that can hold formulae back for the duration of an apply
// (brew pin). Pin records the prior pin set, then pins names; Restore puts the prior set back
// exactly and is safe to call with nothing recorded.
type Pinner interface {
	Pin(ctx context.Context, names []string) error
	Restore(ctx context.Context) error
}

// Janitor is implemented by a manager that leaves scratch behind when a run dies; Cleanup removes
// it and runs under the apply lock.
type Janitor interface {
	Cleanup(ctx context.Context) error
}

// Versioner is implemented by a manager whose Installed omits some installed packages (brew lists
// a dependency-only formula only while outdated): apply re-reads one package's version through it.
type Versioner interface {
	InstalledVersion(ctx context.Context, name string) (string, error)
}

// Refresher is implemented by a manager that updates itself or its metadata before an unnamed apply.
type Refresher interface {
	Refresh(ctx context.Context) (string, error)
}

// Finisher is implemented by a manager with host-wide cleanup to run after an unnamed apply.
type Finisher interface {
	Finish(ctx context.Context) (string, error)
}

// Transactor is implemented by a system package manager: apply --system upgrades it in one command
// that owns the terminal, never row by row through Update.
type Transactor interface {
	Versioner
	// Transaction is the argv upgrading pending, or everything when all is set, never past held.
	Transaction(pending, held []string, all bool) ([]string, error)
}
