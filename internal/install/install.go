// Package install installs the listed tools that are missing, in user space, through go, uv, bun,
// cargo or a checksum-pinned release download. It never touches one that is present: updating is apply's job.
package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// timeout bounds one install, so a hung one cannot hold the apply lock for good.
const timeout = 15 * time.Minute

// prerequisite is the command that gets each missing manager.
var prerequisite = map[string]string{
	"go":    "sudo dnf install golang",
	"uv":    "curl -LsSf https://astral.sh/uv/install.sh | sh",
	"bun":   "curl -fsSL https://bun.sh/install | bash",
	"cargo": "curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh",
}

// Options configure Run.
type Options struct {
	DryRun bool
	Holds  hold.File
	Home   string
	// Exec runs one command and returns its combined output; nil means sh.Combined.
	Exec func(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)
	// Fetch opens a URL's body; nil means an HTTP GET.
	Fetch func(ctx context.Context, url string) (io.ReadCloser, error)
}

// Run installs each missing tool and returns how many are still missing (held ones not counted).
func Run(ctx context.Context, w io.Writer, list map[string]tools.Install, o Options) int {
	if o.Exec == nil {
		o.Exec = sh.Combined
	}
	if o.Fetch == nil {
		o.Fetch = get
	}
	dirs := binDirs(ctx, o)
	missing := 0
	for _, name := range slices.Sorted(maps.Keys(list)) {
		rel := list[name].Release
		mgr, argv := "release", []string(nil)
		if rel == nil {
			mgr, argv = command(list[name])
		}
		if path, onPath := find(name, dirs); path != "" {
			if onPath {
				fmt.Fprintf(w, "%s: present\n", name)
			} else {
				fmt.Fprintf(w, "%s: present at %s, which is not on PATH\n", name, path)
			}
			continue
		}
		if h, ok := o.Holds.Find(time.Now(), mgr, name); ok && !h.Expired(time.Now()) {
			fmt.Fprintf(w, "%s: held, not installed (deckhand hold --rm to allow)\n", name)
			continue
		}
		if _, err := exec.LookPath(mgr); rel == nil && err != nil {
			fmt.Fprintf(w, "%s: needs %s; get it with: %s\n", name, mgr, prerequisite[mgr])
			missing++
			continue
		}
		if o.DryRun {
			if rel != nil {
				fmt.Fprintf(w, "%s: would download: %s\n", name, rel.URL())
			} else {
				fmt.Fprintf(w, "%s: would run: %s\n", name, strings.Join(argv, " "))
			}
			missing++
			continue
		}
		var err error
		if rel != nil {
			err = release(ctx, o, name, *rel, w)
		} else {
			err = one(ctx, o, name, argv, dirs, w)
		}
		if err != nil {
			fmt.Fprintf(w, "%s: failed: %v\n", name, err)
			missing++
		}
	}
	return missing
}

func one(ctx context.Context, o Options, name string, argv, dirs []string, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := o.Exec(ctx, "", nil, argv[0], argv[1:]...)
	if err != nil {
		fmt.Fprint(w, out)
		return err
	}
	path, onPath := find(name, dirs)
	if path == "" {
		return errors.New(strings.Join(argv, " ") + " succeeded but left no binary of that name: the table name must be the binary's")
	}
	installed(w, name, path, onPath)
	return nil
}

func installed(w io.Writer, name, path string, onPath bool) {
	switch {
	case onPath:
		fmt.Fprintf(w, "%s: installed\n", name)
	default:
		fmt.Fprintf(w, "%s: installed at %s; add %s to PATH\n", name, path, filepath.Dir(path))
	}
}

func command(t tools.Install) (mgr string, argv []string) {
	switch {
	case t.Go != "":
		spec := t.Go
		if !strings.Contains(spec, "@") {
			spec += "@latest"
		}
		return "go", []string{"go", "install", spec}
	case t.UV != "":
		return "uv", []string{"uv", "tool", "install", t.UV}
	case t.Bun != "":
		return "bun", []string{"bun", "add", "-g", t.Bun}
	}
	return "cargo", []string{"cargo", "install", t.Cargo}
}

// find looks on PATH, then in the managers' bin dirs: a tool installed off PATH is not missing, and
// installing over it would replace it.
func find(name string, dirs []string) (path string, onPath bool) {
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p, false
		}
	}
	return "", false
}

func binDirs(ctx context.Context, o Options) []string {
	dirs := []string{
		filepath.Join(o.Home, ".local", "bin"), filepath.Join(o.Home, "go", "bin"),
		filepath.Join(o.Home, ".cargo", "bin"), filepath.Join(o.Home, ".bun", "bin"),
	}
	for _, v := range []string{"GOBIN", "UV_TOOL_BIN_DIR", "XDG_BIN_HOME", "BUN_INSTALL_BIN"} {
		if d := os.Getenv(v); d != "" {
			dirs = append(dirs, d)
		}
	}
	for _, v := range []string{"CARGO_HOME", "CARGO_INSTALL_ROOT", "BUN_INSTALL"} {
		if d := os.Getenv(v); d != "" {
			dirs = append(dirs, filepath.Join(d, "bin"))
		}
	}
	// GOBIN and GOPATH may be set with `go env -w`, which the environment does not show.
	if _, err := exec.LookPath("go"); err == nil {
		if out, err := o.Exec(ctx, "/", nil, "go", "env", "GOBIN", "GOPATH"); err == nil {
			gobin, gopath, _ := strings.Cut(out, "\n")
			if gobin = strings.TrimSpace(gobin); gobin != "" {
				dirs = append(dirs, gobin)
			}
			for _, p := range filepath.SplitList(strings.TrimSpace(gopath)) {
				dirs = append(dirs, filepath.Join(p, "bin"))
			}
		}
	}
	return dirs
}
