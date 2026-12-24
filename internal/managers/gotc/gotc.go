// Package gotc reports and updates a pinned Go toolchain (GOTOOLCHAIN=goX+auto in go's env file).
package gotc

import (
	"context"
	"errors"
	"fmt"
	"go/version"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// Manager is the Go toolchain manager.
type Manager struct{ manager.Judge }

// New returns the manager.
func New() *Manager { return &Manager{} }

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "gotc" }

var pinRE = regexp.MustCompile(`^go\d`)

// Detect reports whether GOTOOLCHAIN pins a version; without a pin Go is the dnf system row.
func (*Manager) Detect() bool {
	if _, err := exec.LookPath("go"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := sh.Run(ctx, "/", nil, "go", "env", "GOTOOLCHAIN")
	return err == nil && pinRE.MatchString(strings.TrimSpace(out))
}

// Prefixes lists no tree.
func (*Manager) Prefixes() []string { return nil }

// Installed reads `go env GOVERSION`.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	out, err := sh.Run(ctx, "/", nil, "go", "env", "GOVERSION")
	if err != nil {
		return nil, fmt.Errorf("go env GOVERSION: %w", err)
	}
	return []manager.Pkg{{Name: "go", Version: strings.TrimPrefix(strings.TrimSpace(out), "go")}}, nil
}

func goVer(s string) string {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	return "go" + s
}

// newer reports whether Go version a is above b. Nothing is newer than a build version cannot
// parse (devel): offering it a stable release could be a downgrade.
func newer(a, b string) bool {
	return version.IsValid(goVer(b)) && version.Compare(goVer(a), goVer(b)) > 0
}

func latestStable(ctx context.Context) (string, error) {
	var rels []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := web.JSON(ctx, "https://go.dev/dl/?mode=json", "", &rels); err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.Stable {
			return strings.TrimPrefix(r.Version, "go"), nil
		}
	}
	return "", errors.New("no stable release in the go.dev index")
}

// Latest reads the Go download index's newest stable release.
func (*Manager) Latest(ctx context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	v, err := latestStable(ctx)
	if err != nil {
		return manager.Release{}, err
	}
	rel := manager.Release{Decided: true, Target: v, Overall: v}
	switch {
	case !newer(v, p.Version):
	case !manager.WithinMax(p, v):
		rel.Flags = []string{"held"}
	default:
		rel.Outdated = true
	}
	return rel, nil
}

// Update pins GOTOOLCHAIN to the target.
func (*Manager) Update(ctx context.Context, _ manager.Pkg, target string) (string, error) {
	if target == "" {
		var err error
		if target, err = latestStable(ctx); err != nil {
			return "", err
		}
	}
	return sh.Combined(ctx, "", nil, "go", "env", "-w", "GOTOOLCHAIN=go"+target+"+auto")
}
