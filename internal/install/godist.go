package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const goIndex = "https://go.dev/dl/?mode=json"

// goDist unpacks the newest stable Go, checked against the sha256 go.dev lists for it, into
// ~/.local/go and links go and gofmt into ~/.local/bin.
func goDist(ctx context.Context, o Options, out *reporter) error {
	body, err := o.Fetch(ctx, goIndex)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	var rels []struct {
		Stable bool `json:"stable"`
		Files  []struct {
			Filename string `json:"filename"`
			OS       string `json:"os"`
			Arch     string `json:"arch"`
			SHA256   string `json:"sha256"`
			Kind     string `json:"kind"`
		} `json:"files"`
	}
	if err := json.NewDecoder(body).Decode(&rels); err != nil {
		return fmt.Errorf("read %s: %w", goIndex, err)
	}
	var file, sum string
	for _, r := range rels {
		if !r.Stable {
			continue
		}
		for _, f := range r.Files {
			if f.OS == runtime.GOOS && f.Arch == runtime.GOARCH && f.Kind == "archive" {
				file, sum = f.Filename, f.SHA256
			}
		}
		break
	}
	if file == "" || file != filepath.Base(file) {
		return errors.New("go.dev lists no stable archive for " + runtime.GOOS + "/" + runtime.GOARCH)
	}
	local := filepath.Join(o.Home, ".local")
	bin, dest := filepath.Join(local, "bin"), filepath.Join(local, "go")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		return err
	}
	for _, p := range []string{dest, filepath.Join(bin, "go"), filepath.Join(bin, "gofmt")} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists", p)
		}
	}
	tmp, err := os.MkdirTemp(local, ".deckhand-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	archive := filepath.Join(tmp, file)
	out.progress("go", "downloading "+file)
	if err := download(ctx, o, "https://go.dev/dl/"+file, archive, sum); err != nil {
		return err
	}
	if log, err := o.Exec(ctx, "", nil, "tar", "-xzf", archive, "-C", tmp); err != nil {
		out.log("go", log)
		return err
	}
	if err := os.Rename(filepath.Join(tmp, "go"), dest); err != nil {
		return err
	}
	for _, n := range []string{"go", "gofmt"} {
		if err := os.Symlink(filepath.Join(dest, "bin", n), filepath.Join(bin, n)); err != nil {
			return err
		}
	}
	return nil
}
