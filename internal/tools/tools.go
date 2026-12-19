// Package tools loads the descriptions of third-party tools no manager covers:
// ~/.config/deckhand/tools.toml and the drop-ins in tools.d/.
package tools

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// SelfUpdate names a JSON or TOML file and a (dotted) key whose truthy value means the tool updates itself.
type SelfUpdate struct {
	File string `toml:"file"`
	Key  string `toml:"key"`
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

type file struct {
	Tool map[string]Tool `toml:"tool"`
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
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is built from the host's own config, clone or tool layout, never from fetched text
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	var f file
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&f); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	for name, t := range f.Tool {
		if len(t.Version) == 0 {
			return fmt.Errorf("%s: tool %q has no version command", path, name)
		}
		if t.SelfUpdate != nil && (t.SelfUpdate.File == "" || t.SelfUpdate.Key == "") {
			return fmt.Errorf("%s: tool %q self_update needs file and key", path, name)
		}
		into[name] = t
	}
	return nil
}

// ExpandHome resolves a leading ~/ against home.
func ExpandHome(p, home string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}
