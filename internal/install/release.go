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
func release(ctx context.Context, o Options, name string, r tools.Release) error {
	bin := filepath.Join(o.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(bin, ".deckhand-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	part := filepath.Join(tmp, "download")
	if err := download(ctx, o, r.URL(), part, r.SHA256); err != nil {
		return err
	}
	if err := os.Chmod(part, 0o755); err != nil { //nolint:gosec // G302: an installed executable
		return err
	}
	dest := filepath.Join(bin, name)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	}
	return os.Rename(part, dest)
}

// download writes url to the new file path, refusing it unless its sha256 is want.
func download(ctx context.Context, o Options, url, path, want string) error {
	body, err := o.Fetch(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a fixed name in our own private directory
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), body)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s: got %s, pinned %s", url, got, want)
	}
	return nil
}

func get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// A redirect off https would let the network choose what runs.
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 9 {
			return fmt.Errorf("refusing the redirect to %s", r.URL)
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return res.Body, nil
}
