package tools

import (
	"bytes"
	_ "embed"
	"fmt"

	"github.com/pelletier/go-toml/v2"
)

//go:embed sets.toml
var setsFile []byte

// Known is every entry `install` knows with no config, and the named sets.
func Known() (map[string]Install, map[string][]string, error) {
	return parseSets(setsFile)
}

func parseSets(data []byte) (map[string]Install, map[string][]string, error) {
	var f struct {
		Set     map[string][]string `toml:"set"`
		Install map[string]Install  `toml:"install"`
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&f); err != nil {
		return nil, nil, fmt.Errorf("parse sets.toml: %w", err)
	}
	all := Builtins()
	for name, in := range f.Install {
		if _, dup := all[name]; dup {
			return nil, nil, fmt.Errorf("sets.toml: %q is already built in", name)
		}
		if err := in.check(name); err != nil {
			return nil, nil, fmt.Errorf("sets.toml: %w", err)
		}
		all[name] = in
	}
	for set, names := range f.Set {
		for _, n := range names {
			if _, ok := all[n]; !ok {
				return nil, nil, fmt.Errorf("sets.toml: set %q names unknown entry %q", set, n)
			}
		}
	}
	return all, f.Set, nil
}
