package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// link is another tool's command as it stood before an install.
type link struct{ path, target, dir string }

// keep records the links that belong to their owner right now.
func keep(home string, links []tools.Link) []link {
	var out []link
	for _, l := range links {
		k := link{path: filepath.Join(home, ".local", "bin", l.Name), dir: filepath.Join(home, l.Dir)}
		if dir, err := filepath.EvalSymlinks(k.dir); err == nil {
			k.dir = dir
		}
		target, err := os.Readlink(k.path)
		if err == nil && k.owned() {
			k.target = target
			out = append(out, k)
		}
	}
	return out
}

func (k link) owned() bool {
	target, err := filepath.EvalSymlinks(k.path)
	return err == nil && strings.HasPrefix(target, k.dir+string(filepath.Separator))
}

// restore puts back each link the installer took; its error names the command that does.
func restore(out *reporter, name string, links []link) error {
	var errs []error
	for _, k := range links {
		if k.owned() {
			continue
		}
		tmp := k.path + ".deckhand"
		err := os.Symlink(k.target, tmp)
		if err == nil {
			err = os.Rename(tmp, k.path)
		}
		if err != nil || !k.owned() {
			errs = append(errs, fmt.Errorf("the installer broke %s; put it back with: ln -sfn '%s' '%s'", k.path, k.target, k.path))
			continue
		}
		out.note(name, "put "+k.path+" back: the installer had taken it")
	}
	return errors.Join(errs...)
}
