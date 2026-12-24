package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "deckhand", "http")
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
	meta, _ := os.ReadFile(k + ".meta") //nolint:gosec // k is a hash under our cache dir
	etag, lastMod, _ := strings.Cut(string(meta), "\n")
	lastMod, _, _ = strings.Cut(lastMod, "\n") // an entry written by a newer layout may carry more lines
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
		body, rerr := os.ReadFile(k + ".body") //nolint:gosec // k is a hash under our cache dir
		if rerr != nil {
			// Meta without a body: drop it and fetch whole.
			_ = os.Remove(k + ".meta")
			_ = resp.Body.Close()
			req.Header.Del("If-None-Match")
			req.Header.Del("If-Modified-Since")
			return c.base.RoundTrip(req)
		}
		_ = resp.Body.Close()
		now := time.Now()
		_ = os.Chtimes(k+".body", now, now)
		_ = os.Chtimes(k+".meta", now, now)
		resp.StatusCode, resp.Status = http.StatusOK, "200 OK"
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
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
			resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), resp.Body))
			return resp, nil
		}
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		c.store(k, et+"\n"+lm, body)
		return resp, nil
	}
	return resp, nil
}

// store writes body before meta, each by rename, so a reader never pairs new meta with an old body.
// Best effort: a failure only costs the next run a full download.
func (c *cache) store(k, meta string, body []byte) {
	if os.MkdirAll(c.dir, 0o700) != nil {
		return
	}
	_ = os.Remove(k + ".meta")
	if writeAtomic(k+".body", body) == nil {
		_ = writeAtomic(k+".meta", []byte(meta))
	}
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(f.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(f.Name())
	}
	return werr
}
