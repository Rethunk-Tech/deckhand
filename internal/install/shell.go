package install

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed shell
var shellFiles embed.FS

const (
	shellDir  = ".config/deckhand/shell"
	blockHead = "# >>> deckhand shell setup >>>"
	blockTail = "# <<< deckhand shell setup <<<"
)

// block sources each file while it exists, so deleting the folder turns the setup off.
func block(names ...string) string {
	var b strings.Builder
	b.WriteString(blockHead + "\n")
	for _, n := range names {
		f := `"$HOME/` + shellDir + "/" + n + `"`
		b.WriteString("[ ! -r " + f + " ] || . " + f + "\n")
	}
	b.WriteString(blockTail + "\n")
	return b.String()
}

// shellSetup writes whichever of the wanted files are absent, after adding the marked block to
// ~/.bashrc and the login file where it is not there yet. Nothing of the person's is rewritten,
// and once the files exist nothing is touched again. It returns the files it changed.
func shellSetup(home string, terminal bool) ([]string, error) {
	names := []string{"path.sh"}
	if terminal {
		names = append(names, "terminal.sh")
	}
	dir := filepath.Join(home, shellDir)
	names = slices.DeleteFunc(names, func(n string) bool {
		_, err := os.Lstat(filepath.Join(dir, n))
		return err == nil
	})
	if len(names) == 0 {
		return nil, nil
	}
	// The file bash reads as a login shell: the first of these that exists.
	login := filepath.Join(home, ".profile")
	for _, n := range []string{".bash_profile", ".bash_login"} {
		if _, err := os.Stat(filepath.Join(home, n)); err == nil {
			login = filepath.Join(home, n)
			break
		}
	}
	var changed []string
	for _, rc := range []struct{ path, block string }{
		{filepath.Join(home, ".bashrc"), block("path.sh", "terminal.sh")},
		{login, block("path.sh")},
	} {
		added, err := appendBlock(rc.path, rc.block)
		if err != nil {
			return changed, err
		}
		if added {
			changed = append(changed, rc.path)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return changed, err
	}
	for _, n := range names {
		src, err := shellFiles.ReadFile("shell/" + n)
		if err != nil {
			return changed, err
		}
		if err := os.WriteFile(filepath.Join(dir, n), src, 0o600); err != nil {
			return changed, err
		}
		changed = append(changed, filepath.Join(dir, n))
	}
	return changed, nil
}

func appendBlock(path, text string) (bool, error) {
	have, err := os.ReadFile(path) //nolint:gosec // G304: the person's own startup file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if strings.Contains(string(have), blockHead) {
		return false, nil
	}
	if len(have) > 0 {
		text = "\n" + text
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644) //nolint:gosec // G302,G304: a new startup file gets the usual mode
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(text)
	return true, errors.Join(err, f.Close())
}
