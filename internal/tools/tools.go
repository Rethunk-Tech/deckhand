// Package tools loads the descriptions of third-party tools no manager covers:
// ~/.config/deckhand/tools.toml and the drop-ins in tools.d/.
package tools

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// SelfUpdate names a JSON or TOML file and a (dotted) key whose truthy value means the tool updates itself.
// DisableEnv instead names a variable that turns off an updater which is otherwise always on, and
// Always marks an updater with no switch at all.
type SelfUpdate struct {
	File       string `toml:"file"`
	Key        string `toml:"key"`
	DisableEnv string `toml:"disable_env"`
	Always     bool   `toml:"always"`
}

// Tool is one entry. Version is required; Update and Latest are argv arrays.
type Tool struct {
	Version    []string    `toml:"version"`
	Update     []string    `toml:"update"`
	Latest     []string    `toml:"latest"`
	SelfUpdate *SelfUpdate `toml:"self_update"`
	// Bins names the PATH binaries the entry owns when the version command is not the tool
	// itself (a `sh -c` that normalises its output); empty means Version[0].
	Bins []string `toml:"bins"`
}

// AppImage describes a GearLever AppImage that updates itself from a GitHub repo's releases.
type AppImage struct {
	// Releases is the owner/repo whose latest release is the newest version.
	Releases string `toml:"releases"`
	// Latest is a command printing the newest version, for an AppImage GearLever cannot track.
	Latest []string `toml:"latest"`
	// Update installs the newest build over $APPIMAGE (the AppImage's path), with Latest.
	Update []string `toml:"update"`
}

// Install is how to get one tool that is missing: exactly one of the TOML fields, or GoDist, is set.
type Install struct {
	Go    string `toml:"go"`
	UV    string `toml:"uv"`
	Bun   string `toml:"bun"`
	Cargo string `toml:"cargo"`
	// Release is a GitHub release binary, placed in ~/.local/bin once its checksum matches.
	Release *Release `toml:"release"`
	// Script is the https URL of the maker's own installer script.
	// Also are other names the binary goes by.
	Also   []string `toml:"also"`
	Script string   `toml:"script"`
	// Args are passed to the script; only sets.toml and built-ins use them.
	Args []string `toml:"args"`
	Brew string   `toml:"brew"`
	// DNF and APT name a system package, listed for the person and never installed.
	DNF string `toml:"dnf"`
	APT string `toml:"apt"`
	// Sources are tried in order; the first usable on this machine wins.
	Sources []Install `toml:"sources"`

	// The rest only built-in entries set.

	// Summed is a download checked against the .sha256 published beside it: a .tar.gz holding the
	// binary, or else the installer itself.
	Summed string `toml:"-"`
	// Nightly is ble.sh's nightly archive.
	Nightly string `toml:"-"`
	// Clone is a git repository cloned to the folder holding Marker.
	Clone string `toml:"-"`
	// Marker is the home-relative file that shows an entry with no binary is installed.
	Marker string `toml:"-"`
	// Unverified says what no checksum covers.
	Unverified string `toml:"-"`
	// GoDist installs the newest Go from go.dev.
	GoDist bool `toml:"-"`
	// Prefix is a directory that must be writable, and that only root can make.
	Prefix string `toml:"-"`
	// Needs are commands that only a root package provides.
	Needs []string `toml:"-"`
	Env   []string `toml:"-"`
	// VersionArgs prints the version; empty means --version.
	VersionArgs []string `toml:"-"`
	// Bin is the command's name where it is not the entry's.
	Bin string `toml:"-"`
	// Impostor marks a binary of this name whose version says so as some other tool's.
	Impostor string `toml:"-"`
	// Keep are another tool's links that this installer must leave working.
	Keep []Link `toml:"-"`
}

// Release pins one asset, a bare executable, of the GitHub release tagged "v"+Version.
type Release struct {
	Repo    string `toml:"repo"`
	Version string `toml:"version"`
	Asset   string `toml:"asset"`
	SHA256  string `toml:"sha256"`
}

// URL is where the pinned asset is downloaded from.
func (r Release) URL() string {
	return "https://github.com/" + r.Repo + "/releases/download/v" + r.Version + "/" + r.Asset
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (r Release) valid() bool {
	return r.Repo != "" && r.Version != "" && r.Asset != "" && sha256Hex.MatchString(r.SHA256)
}

type file struct {
	Install  map[string]Install  `toml:"install"`
	Tool     map[string]Tool     `toml:"tool"`
	AppImage map[string]AppImage `toml:"appimage"`
}

// Dir is the config directory holding tools.toml and tools.d.
func Dir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config dir: %w", err)
	}
	return filepath.Join(dir, "deckhand"), nil
}

// configFiles lists tools.toml, then the sorted drop-ins: later files are read over earlier ones.
func configFiles(dir string) ([]string, error) {
	drops, err := filepath.Glob(filepath.Join(dir, "tools.d", "*.toml"))
	if err != nil {
		return nil, fmt.Errorf("glob tools.d: %w", err)
	}
	slices.Sort(drops)
	return append([]string{filepath.Join(dir, "tools.toml")}, drops...), nil
}

// Load reads dir/tools.toml and dir/tools.d/*.toml. A drop-in beats tools.toml per tool; a tool
// named by two drop-ins is an error, since each tool has one home.
func Load(dir string) (map[string]Tool, error) {
	out := map[string]Tool{}
	files, err := configFiles(dir)
	if err != nil {
		return nil, err
	}
	if err := loadFile(files[0], out); err != nil {
		return nil, err
	}
	seen := map[string]string{}
	for _, d := range files[1:] {
		one := map[string]Tool{}
		if err := loadFile(d, one); err != nil {
			return nil, err
		}
		for name, t := range one {
			if prev, dup := seen[name]; dup {
				return nil, fmt.Errorf("tool %q is in both %s and %s", name, prev, d)
			}
			seen[name] = d
			out[name] = t
		}
	}
	return out, nil
}

func loadFile(path string, into map[string]Tool) error {
	f, err := readFile(path)
	if err != nil {
		return err
	}
	for name, t := range f.Tool {
		if len(t.Version) == 0 {
			return fmt.Errorf("%s: tool %q has no version command", path, name)
		}
		if su := t.SelfUpdate; su != nil && !su.Always && su.DisableEnv == "" && (su.File == "" || su.Key == "") {
			return fmt.Errorf("%s: tool %q self_update needs file and key, disable_env, or always", path, name)
		}
		into[name] = t
	}
	return nil
}

// check refuses an entry that does not say exactly how to get one binary.
func (in Install) check(name string) error {
	if name != filepath.Base(name) {
		return fmt.Errorf("install %q needs a plain binary name", name)
	}
	if len(in.Sources) == 0 {
		return in.checkSource(name)
	}
	if n := in.methods(); n != 0 {
		return fmt.Errorf("install %q: sources excludes every other key", name)
	}
	for _, s := range in.Sources {
		if len(s.Sources) > 0 {
			return fmt.Errorf("install %q: a source cannot list sources", name)
		}
		if err := s.checkSource(name); err != nil {
			return err
		}
	}
	return nil
}

// methods counts the ways in names; a system package is one way, whatever it is called where.
func (in Install) methods() int {
	n := 0
	for _, s := range []string{in.Go, in.UV, in.Bun, in.Cargo, in.Brew, in.Script, in.DNF + in.APT} {
		if s != "" {
			n++
		}
	}
	if in.Release != nil {
		n++
	}
	return n
}

func (in Install) checkSource(name string) error {
	flag := slices.ContainsFunc([]string{in.Go, in.UV, in.Bun, in.Cargo, in.Brew, in.DNF, in.APT}, func(s string) bool {
		return strings.HasPrefix(s, "-") || strings.ContainsAny(s, "\n;&|$`")
	})
	if in.methods() != 1 || flag {
		return fmt.Errorf("install %q needs exactly one of go, uv, bun, cargo, brew, script, release or dnf/apt", name)
	}
	if in.Script != "" && !strings.HasPrefix(in.Script, "https://") {
		return fmt.Errorf("install %q: script must be an https URL", name)
	}
	if in.Release != nil && !in.Release.valid() {
		return fmt.Errorf("install %q: release needs repo, version, asset and sha256 (64 lowercase hex)", name)
	}
	return nil
}

// LoadInstalls reads the [install.NAME] tables of dir/tools.toml and tools.d/*.toml, keyed by the
// binary's name. As in Load, a drop-in beats tools.toml and two drop-ins may not share a name.
func LoadInstalls(dir string) (map[string]Install, error) {
	files, err := configFiles(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]Install{}
	seen := map[string]string{}
	for i, p := range files {
		f, err := readFile(p)
		if err != nil {
			return nil, err
		}
		for name, in := range f.Install {
			if err := in.check(name); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			if prev, dup := seen[name]; dup {
				return nil, fmt.Errorf("install %q is in both %s and %s", name, prev, p)
			}
			if i > 0 {
				seen[name] = p
			}
			out[name] = in
		}
	}
	return out, nil
}

// LoadAppImages reads the [appimage.NAME] tables of dir/tools.toml and tools.d/*.toml, keyed by
// the name GearLever lists (minus its commit suffix); a later drop-in beats earlier files.
func LoadAppImages(dir string) (map[string]AppImage, error) {
	files, err := configFiles(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]AppImage{}
	for _, p := range files {
		f, err := readFile(p)
		if err != nil {
			return nil, err
		}
		for name, a := range f.AppImage {
			if a.Releases == "" && len(a.Latest) == 0 {
				return nil, fmt.Errorf("%s: appimage %q has neither a releases repo nor a latest command", p, name)
			}
			out[name] = a
		}
	}
	return out, nil
}

func readFile(path string) (file, error) {
	var f file
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("read %s: %w", path, err)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&f); err != nil {
		return f, fmt.Errorf("parse %s: %w", path, err)
	}
	return f, nil
}

// ExpandHome resolves a leading ~/ against home.
func ExpandHome(p, home string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}
