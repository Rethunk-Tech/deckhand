// Package install installs the listed tools that are missing, in user space, through go, uv, bun,
// cargo, a checksum-pinned release download, the go.dev archive or a maker's installer script. It
// never touches one that is present: updating is apply's job.
package install

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/sh"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// timeout bounds one install, so a hung one cannot hold the apply lock for good.
const timeout = 15 * time.Minute

const versionTimeout = 30 * time.Second

// prerequisite is the command that gets each missing manager.
var prerequisite = map[string]string{
	"go":    "deckhand install go",
	"uv":    "deckhand install uv",
	"bun":   "deckhand install bun",
	"brew":  "deckhand install brew",
	"cargo": "curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh",
}

// Options configure Run.
type Options struct {
	DryRun bool
	// JSON writes one event object per line instead of text.
	JSON  bool
	Holds hold.File
	Home  string
	// Exec runs one command and returns its combined output; nil means sh.Combined.
	Exec func(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)
	// Fetch opens a URL's body; nil means an HTTP GET.
	Fetch func(ctx context.Context, url string) (io.ReadCloser, error)
}

// runtimes are installed first: other entries are built with them.
var runtimes = []string{"brew", "go", "uv", "bun"}

// Run installs each missing tool and returns how many are still missing (held ones not counted).
func Run(ctx context.Context, w io.Writer, list map[string]tools.Install, o Options) int {
	o = o.defaults()
	out := &reporter{w: w, json: o.JSON}
	dirs := binDirs(ctx, o)
	names := slices.Sorted(maps.Keys(list))
	slices.SortStableFunc(names, func(a, b string) int {
		return cmp.Compare(rank(a), rank(b))
	})
	missing := 0
	for _, name := range names {
		if !install1(ctx, o, out, name, list[name], dirs) {
			missing++
		}
	}
	out.flush()
	return missing
}

func rank(name string) int {
	if i := slices.Index(runtimes, name); i >= 0 {
		return i
	}
	return len(runtimes)
}

func (o Options) defaults() Options {
	if o.Exec == nil {
		o.Exec = sh.Combined
	}
	if o.Fetch == nil {
		o.Fetch = get
	}
	return o
}

// install1 handles one entry and reports false while it is still missing and not held.
func install1(ctx context.Context, o Options, out *reporter, name string, t tools.Install, dirs []string) bool {
	s := look(ctx, o, name, t, dirs)
	if s.path != "" {
		out.present(name, s)
		return true
	}
	entry := t
	t = choose(entry, dirs)
	mgr, argv := method(t)
	if h, ok := o.Holds.Find(time.Now(), mgr, name); ok && !h.Expired(time.Now()) {
		out.held(name)
		return true
	}
	if mgr == "system" {
		out.system(name, []string{t.DNF}, []string{t.APT})
		return false
	}
	if pkgs := missingPackages(t); len(pkgs) > 0 {
		out.system(name, pkgs, pkgs)
		return false
	}
	if t.Prefix != "" && !writable(t.Prefix) {
		out.prefix(name, t.Prefix)
		return false
	}
	if argv != nil {
		bin, onPath := find(mgr, dirs)
		if bin == "" {
			out.fail(name, "needs "+mgr+"; get it with: "+prerequisite[mgr], fmt.Sprintf("needs %s; get it with: %s", mgr, prerequisite[mgr]))
			return false
		}
		if !onPath {
			argv[0] = bin
		}
	}
	source := ""
	switch {
	case t.Release != nil:
		source = t.Release.URL()
	case t.Script != "":
		source = t.Script
	case t.GoDist:
		source = goIndex
	}
	if o.DryRun {
		switch {
		case t.Release != nil:
			out.would(name, "would download: "+source)
		case t.Script != "":
			out.would(name, "would run the installer at "+source)
		case t.GoDist:
			out.would(name, "would download the newest Go listed at "+source)
		default:
			out.would(name, "would run: "+mgr+" "+strings.Join(argv[1:], " "))
		}
		return false
	}
	if source == "" {
		source = mgr + " " + strings.Join(argv[1:], " ")
	}
	out.start(name, mgr, source)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var err error
	kept := keep(o.Home, t.Keep)
	switch {
	case t.Release != nil:
		err = release(ctx, o, name, *t.Release)
	case t.Script != "":
		err = script(ctx, o, out, name, t)
	case t.GoDist:
		err = goDist(ctx, o, out)
	default:
		var log string
		if log, err = o.Exec(ctx, "", nil, argv[0], argv[1:]...); err != nil {
			out.log(name, log)
		}
	}
	// A failed installer may already have moved another tool's link.
	if kerr := restore(out, name, kept); kerr != nil {
		err = errors.Join(err, kerr)
	}
	if err == nil {
		s = look(ctx, o, name, entry, dirs)
		switch {
		case s.path == "":
			err = errors.New("the install succeeded but left no working " + name + ": the table name must be the binary's")
		case s.version == "" && s.checked && (t.Script != "" || t.GoDist):
			err = fmt.Errorf("installed at %s, but it printed no version", s.path)
		}
	}
	if err != nil {
		out.fail(name, err.Error(), "failed: "+err.Error())
		return false
	}
	out.done(name, s)
	return true
}

type state struct {
	path, version string
	onPath        bool
	// checked is set for a built-in, whose version deckhand knows how to read.
	checked bool
	// note says why a binary of this name does not count.
	note string
}

// look finds name and, for a built-in, reads its version: nothing else is known to be safe to run.
func look(ctx context.Context, o Options, name string, t tools.Install, dirs []string) state {
	path, onPath := find(name, dirs)
	for i := 0; path == "" && i < len(t.Also); i++ {
		path, onPath = find(t.Also[i], dirs)
	}
	s := state{path: path, onPath: onPath, checked: known(name, t)}
	if path == "" || !s.checked {
		return s
	}
	args := t.VersionArgs
	if len(args) == 0 {
		args = []string{"--version"}
	}
	vctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := o.Exec(vctx, "", nil, path, args...)
	if t.Impostor != "" && strings.HasPrefix(strings.TrimSpace(out), t.Impostor) {
		return state{checked: true, note: path + " is " + t.Impostor + "'s, not " + name}
	}
	if err == nil {
		s.version = firstVersion(name, out)
	}
	return s
}

// firstVersion is the first version in out: what follows it is a library's, and a Go toolchain's
// is only Go's own.
func firstVersion(name, out string) string {
	for word := range strings.FieldsSeq(out) {
		if name != "go" && strings.HasPrefix(strings.TrimLeft(word, "("), "go1.") {
			continue
		}
		if v := manager.CLIVersion(word); v != "" {
			return v
		}
	}
	return ""
}

// known reports whether t is deckhand's own entry for name, not the user's.
func known(name string, t tools.Install) bool {
	all, _, err := tools.Known()
	b, ok := all[name]
	return err == nil && ok && reflect.DeepEqual(b, t)
}

// choose is the first of an entry's sources that works here; with none, the first says what is missing.
func choose(t tools.Install, dirs []string) tools.Install {
	for _, s := range t.Sources {
		mgr, argv := method(s)
		usable := len(missingPackages(s)) == 0
		switch {
		case mgr == "system":
			usable = (hostManager() == "apt" && s.APT != "") || (hostManager() == "dnf" && s.DNF != "")
		case argv != nil:
			bin, _ := find(mgr, dirs)
			usable = bin != ""
		}
		if usable {
			return s
		}
	}
	for _, s := range t.Sources {
		// A system package with no name here says nothing useful about what is missing.
		if mgr, _ := method(s); mgr != "system" || (hostManager() == "apt" && s.APT != "") || (hostManager() == "dnf" && s.DNF != "") {
			return s
		}
	}
	if len(t.Sources) > 0 {
		return t.Sources[0]
	}
	return t
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".deckhand-*")
	if err != nil {
		return false
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return true
}

// method is the kind of an entry, with the command for those a language tool builds.
func method(t tools.Install) (string, []string) {
	switch {
	case t.Release != nil:
		return "release", nil
	case t.Script != "":
		return "script", nil
	case t.GoDist:
		return "go.dev", nil
	case t.DNF+t.APT != "":
		return "system", nil
	}
	return command(t)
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
	case t.Brew != "":
		return "brew", []string{"brew", "install", t.Brew}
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
		filepath.Join(tools.BrewPrefix, "bin"), filepath.Join(o.Home, ".grok", "bin"), filepath.Join(o.Home, ".local", "go", "bin"),
		filepath.Join(manager.CargoHome(), "bin"), filepath.Join(manager.CargoInstallRoot(), "bin"),
		manager.UVToolBinDir(), manager.BunInstallBin(),
	}
	if d := os.Getenv("GOBIN"); d != "" {
		dirs = append(dirs, d)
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
