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

// Install is how to get one tool that is missing: exactly one field is set.
type Install struct {
	Go    string `toml:"go"`
	UV    string `toml:"uv"`
	Bun   string `toml:"bun"`
	Cargo string `toml:"cargo"`
	// Release is a GitHub release binary, placed in ~/.local/bin once its checksum matches.
	Release *Release `toml:"release"`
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

// Load reads dir/tools.toml and dir/tools.d/*.toml. A drop-in beats tools.toml per tool; a tool
// named by two drop-ins is an error, since each tool has one home.
func Load(dir string) (map[string]Tool, error) {
	out := map[string]Tool{}
	if err := loadFile(filepath.Join(dir, "tools.toml"), out); err != nil {
		return nil, err
	}
	drops, err := filepath.Glob(filepath.Join(dir, "tools.d", "*.toml"))
	if err != nil {
		return nil, fmt.Errorf("glob tools.d: %w", err)
	}
	slices.Sort(drops)
	seen := map[string]string{}
	for _, d := range drops {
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

// LoadInstalls reads the [install.NAME] tables of dir/tools.toml and tools.d/*.toml, keyed by the
// binary's name. As in Load, a drop-in beats tools.toml and two drop-ins may not share a name.
func LoadInstalls(dir string) (map[string]Install, error) {
	drops, err := filepath.Glob(filepath.Join(dir, "tools.d", "*.toml"))
	if err != nil {
		return nil, fmt.Errorf("glob tools.d: %w", err)
	}
	slices.Sort(drops)
	out := map[string]Install{}
	seen := map[string]string{}
	for i, p := range append([]string{filepath.Join(dir, "tools.toml")}, drops...) {
		f, err := readFile(p)
		if err != nil {
			return nil, err
		}
		for name, in := range f.Install {
			set := slices.DeleteFunc([]string{in.Go, in.UV, in.Bun, in.Cargo}, func(s string) bool { return s == "" })
			methods := len(set)
			if in.Release != nil {
				methods++
			}
			if methods != 1 || (len(set) == 1 && strings.HasPrefix(set[0], "-")) || name != filepath.Base(name) {
				return nil, fmt.Errorf("%s: install %q needs a plain binary name and exactly one of go, uv, bun, cargo or release", p, name)
			}
			if in.Release != nil && !in.Release.valid() {
				return nil, fmt.Errorf("%s: install %q: release needs repo, version, asset and sha256 (64 lowercase hex)", p, name)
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
	drops, err := filepath.Glob(filepath.Join(dir, "tools.d", "*.toml"))
	if err != nil {
		return nil, fmt.Errorf("glob tools.d: %w", err)
	}
	slices.Sort(drops)
	out := map[string]AppImage{}
	for _, p := range append([]string{filepath.Join(dir, "tools.toml")}, drops...) {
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
