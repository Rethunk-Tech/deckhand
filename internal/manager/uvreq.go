package manager

import (
	"fmt"
	"net/url"
	"strings"
)

// UVRequirement rebuilds one requirement of a uv receipt as a command-line requirement
// (`name[extras]spec` or `name[extras] @ git+URL`). Any other source or key is an error, since a
// reinstall would silently drop it.
func UVRequirement(r map[string]any) (string, error) {
	name, _ := r["name"].(string)
	var spec, git, extras string
	for k, v := range r {
		switch k {
		case "name":
		case "specifier":
			spec, _ = v.(string)
		case "git":
			git, _ = v.(string)
		case "extras":
			list, _ := v.([]any)
			var ex []string
			for _, e := range list {
				ex = append(ex, fmt.Sprint(e))
			}
			if len(ex) > 0 {
				extras = "[" + strings.Join(ex, ",") + "]"
			}
		default:
			return "", fmt.Errorf("uv requirement %s: cannot rebuild its %q", name, k)
		}
	}
	name += extras
	if git == "" {
		return name + spec, nil
	}
	u, err := url.Parse(git)
	if err != nil {
		return "", fmt.Errorf("uv requirement %s: %w", name, err)
	}
	var ref, fragment string
	for k, v := range u.Query() {
		switch k {
		case "rev", "tag", "branch":
			ref = "@" + v[0]
		case "subdirectory":
			fragment = "#subdirectory=" + v[0]
		default:
			return "", fmt.Errorf("uv requirement %s: cannot rebuild git %q", name, k)
		}
	}
	u.RawQuery, u.Fragment = "", ""
	return name + " @ git+" + u.String() + ref + fragment, nil
}
