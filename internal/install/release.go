package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// release downloads into a private directory beside the destination and renames the file into
// ~/.local/bin only once its checksum matches, so nothing unverified is ever runnable by name.
func release(ctx context.Context, o Options, name string, r tools.Release, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	bin := filepath.Join(o.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(bin, ".deckhand-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	body, err := o.Fetch(ctx, r.URL())
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	part := filepath.Join(tmp, "download")
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a fixed name in our own private directory
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), body)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("download %s: %w", r.URL(), err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != r.SHA256 {
		return fmt.Errorf("checksum mismatch for %s: got %s, pinned %s", r.URL(), got, r.SHA256)
	}
	if err := os.Chmod(part, 0o755); err != nil { //nolint:gosec // G302: an installed executable
		return err
	}
	dest := filepath.Join(bin, name)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	_, onPath := find(name, []string{bin})
	installed(w, name, dest, onPath)
	return nil
}

func get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return res.Body, nil
}
