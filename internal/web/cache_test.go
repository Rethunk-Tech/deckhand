package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestDefaultCacheDirIgnoresXDGCacheHome(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	h, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(h, ".cache", "deckhand", "http")
	if got := defaultCacheDir(); got != want {
		t.Errorf("defaultCacheDir = %q", got)
	}
}

func TestCacheServesStoredBodyOn304(t *testing.T) {
	t.Parallel()
	full, cond := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			cond++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full++
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, "index")
	}))
	defer srv.Close()
	hc := &http.Client{Transport: &cache{dir: t.TempDir(), base: http.DefaultTransport}}
	for range 3 {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(b) != "index" {
			t.Fatalf("got %d %q", resp.StatusCode, b)
		}
	}
	if full != 1 || cond != 2 {
		t.Errorf("full %d cond %d", full, cond)
	}
}

func TestCachePassesThroughABodyLargerThanTheLimit(t *testing.T) {
	t.Parallel()
	n := maxBody + 32
	payload := bytes.Repeat([]byte("x"), n)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"big"`)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	hc := &http.Client{Transport: &cache{dir: t.TempDir(), base: http.DefaultTransport}}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || len(b) != n {
		t.Fatalf("got %d %v", len(b), err)
	}
}

func TestTextReadsPastTheOld16MiBCap(t *testing.T) {
	n := (16 << 20) + 8
	payload := bytes.Repeat([]byte("y"), n)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	got, err := Text(t.Context(), srv.URL)
	if err != nil || len(got) != n {
		t.Fatalf("Text = %d %v", len(got), err)
	}
}

func TestCacheServesStoredBodyOnLastModified(t *testing.T) {
	t.Parallel()
	full, cond := 0, 0
	const lm = "Wed, 21 Oct 2015 07:28:00 GMT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Modified-Since") == lm {
			cond++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full++
		w.Header().Set("Last-Modified", lm)
		_, _ = io.WriteString(w, "stamp")
	}))
	defer srv.Close()
	hc := &http.Client{Transport: &cache{dir: t.TempDir(), base: http.DefaultTransport}}
	for range 2 {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(b) != "stamp" {
			t.Fatalf("got %d %q", resp.StatusCode, b)
		}
	}
	if full != 1 || cond != 1 {
		t.Errorf("full %d cond %d", full, cond)
	}
}

func TestCacheRefetchesADamagedEntry(t *testing.T) {
	t.Parallel()
	full := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full++
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, "index")
	}))
	defer srv.Close()
	dir := t.TempDir()
	hc := &http.Client{Transport: &cache{dir: dir, base: http.DefaultTransport}}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		_ = os.WriteFile(filepath.Join(dir, e.Name()), []byte("cut short"), 0o600)
	}
	resp, err = hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "index" || full != 2 {
		t.Fatalf("got %q full %d", b, full)
	}
}

func TestConcurrentStoresNeverMixTwoResponses(t *testing.T) {
	t.Parallel()
	c := &cache{dir: t.TempDir()}
	k := filepath.Join(c.dir, "k")
	var wg sync.WaitGroup
	for i := range 8 {
		v := strconv.Itoa(i)
		wg.Go(func() {
			for range 50 {
				c.store(k, v, "", []byte("line\n"+v))
				if etag, _, body := load(k); string(body) != "line\n"+etag {
					t.Errorf("etag %q with body %q", etag, body)
				}
			}
		})
	}
	wg.Wait()
}

func TestPruneIdleKeepsRecentlyUsed(t *testing.T) {
	t.Parallel()
	c := &cache{dir: t.TempDir()}
	now := time.Now()
	for name, age := range map[string]time.Duration{"old.body": 25 * time.Hour, "new.body": time.Hour} {
		p := filepath.Join(c.dir, name)
		_ = os.WriteFile(p, nil, 0o600)
		_ = os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	c.pruneIdle(now)
	if _, err := os.Stat(filepath.Join(c.dir, "old.body")); !os.IsNotExist(err) {
		t.Error("idle entry kept")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "new.body")); err != nil {
		t.Error("recent entry removed")
	}
}
