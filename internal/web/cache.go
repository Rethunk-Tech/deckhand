package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
)

// idle is how long an entry may go unused before it is removed: a tool or manager that is gone
// is never looked up again.
const idle = 24 * time.Hour

// maxBody is the largest lookup body and the largest body kept on disk; a larger cache
// candidate is passed through uncached.
const maxBody = 32 << 20

// cache revalidates GETs with the ETag or Last-Modified of the last 200 and serves the stored
// body on a 304, so an unchanged index is not downloaded again.
type cache struct {
	dir   string // Empty disables the cache.
	base  http.RoundTripper
	prune sync.Once
}

// pruneIdle removes entries whose mtime, refreshed on every use, is older than idle.
func (c *cache) pruneIdle(now time.Time) {
	ents, _ := os.ReadDir(c.dir)
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > idle {
			_ = os.Remove(filepath.Join(c.dir, e.Name()))
		}
	}
}

func defaultCacheDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".cache", "deckhand", "http")
}

// key covers the headers that change the answer, so one token's private body never serves another.
func (c *cache) key(req *http.Request) string {
	h := sha256.Sum256([]byte(req.URL.String() + "\n" + req.Header.Get("Accept") + "\n" + req.Header.Get("Authorization")))
	return filepath.Join(c.dir, hex.EncodeToString(h[:]))
}

func (c *cache) RoundTrip(req *http.Request) (*http.Response, error) {
	if c.dir == "" || req.Method != http.MethodGet {
		return c.base.RoundTrip(req)
	}
	c.prune.Do(func() { c.pruneIdle(time.Now()) })
	k := c.key(req)
	etag, lastMod, stored := load(k)
	if etag != "" || lastMod != "" {
		req = req.Clone(req.Context())
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastMod != "" {
			req.Header.Set("If-Modified-Since", lastMod)
		}
	}
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusNotModified:
		if etag == "" && lastMod == "" { // the caller's own conditional request
			return resp, nil
		}
		_ = resp.Body.Close()
		now := time.Now()
		_ = os.Chtimes(k, now, now)
		resp.StatusCode, resp.Status = http.StatusOK, "200 OK"
		resp.Body = io.NopCloser(bytes.NewReader(stored))
		resp.ContentLength = int64(len(stored))
		resp.Header.Del("Content-Encoding")
		return resp, nil
	case http.StatusOK:
		et, lm := resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
		if et == "" && lm == "" {
			return resp, nil
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if rerr != nil {
			_ = resp.Body.Close()
			return nil, rerr
		}
		if len(body) > maxBody {
			resp.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
			return resp, nil
		}
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		c.store(k, et, lm, body)
		return resp, nil
	}
	return resp, nil
}

// load reads an entry: the ETag line, the Last-Modified line, then the body. All are empty when
// there is no entry.
func load(k string) (etag, lastMod string, body []byte) {
	b, err := os.ReadFile(k) //nolint:gosec // k is a hash under our cache dir
	if err != nil {
		return "", "", nil
	}
	et, rest, ok := bytes.Cut(b, []byte("\n"))
	lm, body, ok2 := bytes.Cut(rest, []byte("\n"))
	if !ok || !ok2 {
		return "", "", nil
	}
	return string(et), string(lm), body
}

// store writes the validators and the body as one file by rename, so two runs storing at once can
// never pair one's ETag with the other's body. Best effort: a failure only costs the next run a
// full download.
func (c *cache) store(k, etag, lastMod string, body []byte) {
	if os.MkdirAll(c.dir, 0o700) != nil {
		return
	}
	_ = safefs.WriteStreamNoSync(k, 0o600, func(w io.Writer) error {
		if _, err := io.WriteString(w, etag+"\n"+lastMod+"\n"); err != nil {
			return err
		}
		_, err := w.Write(body)
		return err
	})
}
