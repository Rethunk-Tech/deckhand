package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// private is a new directory only this user can read, under deckhand's cache; done removes it.
func private(home string) (dir string, done func(), err error) {
	cache := filepath.Join(home, ".cache", "deckhand")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", nil, err
	}
	dir, err = os.MkdirTemp(cache, "install-*")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// published is the sha256 the maker publishes beside url.
func published(ctx context.Context, o Options, url string) (string, error) {
	body, err := o.Fetch(ctx, url+".sha256")
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, 1024))
	if err != nil {
		return "", err
	}
	sum, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	if len(sum) != 64 {
		return "", fmt.Errorf("%s.sha256 holds no checksum", url)
	}
	return strings.ToLower(sum), nil
}

// summed downloads t.Summed, checks it against its published checksum, and then either takes the
// binary called name out of a .tar.gz into ~/.local/bin, or runs the download as the installer.
func summed(ctx context.Context, o Options, out *reporter, name string, t tools.Install) error {
	sum, err := published(ctx, o, t.Summed)
	if err != nil {
		return err
	}
	tmp, done, err := private(o.Home)
	if err != nil {
		return err
	}
	defer done()
	file := filepath.Join(tmp, path.Base(t.Summed))
	if err := download(ctx, o, t.Summed, file, sum); err != nil {
		return err
	}
	if !strings.HasSuffix(file, ".tar.gz") {
		if err := os.Chmod(file, 0o700); err != nil { //nolint:gosec // G302: the installer is run
			return err
		}
		return runScript(ctx, out, name, t, o.Home, file, append([]string{file}, t.Args...))
	}
	if log, err := o.Exec(ctx, "", nil, "tar", "-xzf", file, "-C", tmp, name); err != nil {
		out.log(name, log)
		return err
	}
	bin := filepath.Join(o.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		return err
	}
	dest := filepath.Join(bin, name)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	}
	return os.Rename(filepath.Join(tmp, name), dest)
}

// nightly unpacks ble.sh's nightly archive and runs its own install step.
func nightly(ctx context.Context, o Options, out *reporter, name string, t tools.Install) error {
	tmp, done, err := private(o.Home)
	if err != nil {
		return err
	}
	defer done()
	body, err := o.Fetch(ctx, t.Nightly)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	file := filepath.Join(tmp, "ble.tar.xz")
	f, err := os.Create(file) //nolint:gosec // G304: a fixed name in our own private directory
	if err != nil {
		return err
	}
	_, err = io.Copy(f, body)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("download %s: %w", t.Nightly, err)
	}
	if log, err := o.Exec(ctx, "", nil, "tar", "-xJf", file, "-C", tmp); err != nil {
		out.log(name, log)
		return err
	}
	share := filepath.Join(o.Home, ".local", "share")
	if err := os.MkdirAll(share, 0o750); err != nil {
		return err
	}
	if log, err := o.Exec(ctx, tmp, nil, "bash", "ble-nightly/ble.sh", "--install", share); err != nil {
		out.log(name, log)
		return err
	}
	return nil
}

func clone(ctx context.Context, o Options, out *reporter, name string, t tools.Install) error {
	dest := filepath.Join(o.Home, filepath.Dir(t.Marker))
	log, err := o.Exec(ctx, "", nil, "git", "clone", "--depth=1", t.Clone, dest)
	if err != nil {
		out.log(name, log)
	}
	return err
}
