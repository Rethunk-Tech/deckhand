// Package lpf reports the packages Fedora's local package factory builds on this host: dnf moves
// only the lpf-* recipe, so the built target stays old until `lpf update` runs.
package lpf

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

// Manager reads rpm and lpf's files. It never runs lpf to report: without the pkg-build group
// active even `lpf state` opens a dialog.
type Manager struct {
	manager.Judge
	// SG is the sg that enters the pkg-build group; Homebrew's ast-grep is also `sg`.
	SG string
	// Terminal reports whether stdin is a terminal someone can answer on.
	Terminal func() bool
}

// New returns the manager.
func New() *Manager {
	return &Manager{SG: "/usr/bin/sg", Terminal: func() bool { return term.IsTerminal(os.Stdin.Fd()) }}
}

// ID is the manager id used in MANAGER: and JSON.
func (*Manager) ID() string { return "lpf" }

// Detect reports whether lpf is on PATH.
func (*Manager) Detect() bool { _, err := exec.LookPath("lpf"); return err == nil }

// Prefixes lists no tree: targets are ordinary system rpms.
func (*Manager) Prefixes() []string { return nil }

// lpf itself honours LPF_DATA and LPF_VAR.
func dataDir() string { return cmp.Or(os.Getenv("LPF_DATA"), "/usr/share/lpf") }
func varDir() string  { return cmp.Or(os.Getenv("LPF_VAR"), "/var/lib/lpf") }

// safeName keeps a directory name safe inside the shell line sg takes.
var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

const qf = "%{VERSION}-%{RELEASE}\n"

func command(name string) string {
	return "/usr/bin/sg pkg-build -c 'PATH=/usr/bin:/usr/sbin lpf update " + name + "'"
}

func installed(ctx context.Context, name string) string {
	out, err := sh.Run(ctx, "", nil, "rpm", "-q", "--qf", qf, name)
	if err != nil {
		return ""
	}
	v, _, _ := strings.Cut(out, "\n")
	return v
}

// recipe is the version the installed recipe builds, read from its spec as lpf does.
func recipe(ctx context.Context, name string) (string, error) {
	spec := filepath.Join(dataDir(), "packages", name, name+".spec")
	out, err := sh.Run(ctx, "", nil, "rpm", "--specfile", spec, "-q", "--qf", qf)
	v, _, _ := strings.Cut(out, "\n")
	if err != nil || v == "" {
		return "", fmt.Errorf("lpf: read %s: %w", spec, cmp.Or(err, os.ErrInvalid))
	}
	return v, nil
}

// Installed lists one row per installed recipe, named after its target.
func (*Manager) Installed(ctx context.Context) ([]manager.Pkg, error) {
	entries, err := os.ReadDir(filepath.Join(dataDir(), "packages"))
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("lpf: %w", err)
	}
	var pkgs []manager.Pkg
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !safeName.MatchString(name) {
			continue
		}
		next, err := recipe(ctx, name)
		if err != nil {
			return nil, err
		}
		p := manager.Pkg{Name: name, Version: installed(ctx, name), Meta: map[string]string{"next": next}}
		state := ""
		if b, err := os.ReadFile(filepath.Join(varDir(), "packages", name, "state")); err == nil { //nolint:gosec // lpf's own state file
			state = strings.TrimSpace(string(b))
		}
		if state != "" && state != "OK" {
			p.Note = "lpf state " + state
		}
		switch p.Version {
		case next:
		case "":
			// A first build is the user's call: info, never applied.
			p.Flags, p.Meta["info_latest"] = []string{"system"}, "1"
			p.Note = strings.TrimPrefix(p.Note+"; never built: "+command(name), "; ")
		default:
			p.Note = strings.TrimPrefix(p.Note+"; "+command(name), "; ")
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// Latest is the recipe's version; like lpf, any difference from the installed one is outdated.
func (*Manager) Latest(_ context.Context, p manager.Pkg, _ string) (manager.Release, error) {
	v := p.Meta["next"]
	return manager.Release{Decided: true, Outdated: v != p.Version, Target: v, Overall: v}, nil
}

// Update runs `lpf update` for one target. From a terminal with DISPLAY (lpf opens its dialogs on
// nothing else, WAYLAND_DISPLAY alone included) the user answers its prompts. Otherwise it runs with
// no display and no terminal, so a prompt fails instead of waiting unseen, and a recipe with a
// licence to accept is not started at all.
func (m *Manager) Update(ctx context.Context, p manager.Pkg, _ string) (string, error) {
	if !safeName.MatchString(p.Name) {
		return "", fmt.Errorf("lpf: unsafe package name %q", p.Name)
	}
	var out string
	var err error
	how := "unattended"
	if os.Getenv("DISPLAY") != "" && m.Terminal() {
		how = "by lpf (licence declined, dialog closed or build failed)"
		err = m.interactive(ctx, p.Name)
	} else {
		if eula, _ := os.ReadDir(filepath.Join(dataDir(), "packages", p.Name, "eula")); len(eula) > 0 {
			return "", fmt.Errorf("lpf: %s asks you to accept its licence, run: %s", p.Name, command(p.Name))
		}
		// setsid drops the terminal sudo would prompt on, and keeps lpf's process-group kill off deckhand.
		out, err = sh.Combined(ctx, "", nil, "setsid", "-w", m.SG, "pkg-build", "-c",
			"PATH=/usr/bin:/usr/sbin exec /usr/bin/lpf -n update "+p.Name)
	}
	// lpf's exit status does not say whether the target moved.
	if installed(ctx, p.Name) != p.Meta["next"] {
		return out, fmt.Errorf("lpf: %s was not rebuilt %s, run: %s", p.Name, how, command(p.Name))
	}
	return out, err
}

// interactive hands lpf the terminal: nothing is captured and nothing times out.
func (m *Manager) interactive(ctx context.Context, name string) error {
	fmt.Fprintf(os.Stderr, "lpf: opening dialogs to rebuild %s; answer them to continue\n", name)
	cmd := exec.CommandContext(ctx, m.SG, "pkg-build", "-c", "PATH=/usr/bin:/usr/sbin exec /usr/bin/lpf update "+name) //nolint:gosec // G204: name matches safeName
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
