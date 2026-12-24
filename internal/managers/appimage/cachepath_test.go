package appimage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSHA1CacheDirIgnoresXDGCacheHome(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	h, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(h, ".cache", "deckhand", "appimage-sha1")
	if got := New().cache; got != want {
		t.Errorf("cache = %q", got)
	}
}
