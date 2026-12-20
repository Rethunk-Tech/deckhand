package appimage_test

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/appimage"
)

func TestZsyncHeader(t *testing.T) {
	t.Parallel()
	sha, v := appimage.ZsyncHeader("zsync: 0.6.2\nFilename: Cursor-3.35.11-x86_64.AppImage\nSHA-1: 9196152f70c5bebf4affb7535636f76585d54631\n\n\x00binary")
	if sha != "9196152f70c5bebf4affb7535636f76585d54631" || v != "3.35.11" {
		t.Errorf("ZsyncHeader = %q %q", sha, v)
	}
}

// The embedded check marks an update pending exactly when the release's SHA-1 is not the file's,
// for a plain zsync URL and for a GitHub release (whose tag supplies the version).
func TestCheckEmbeddedComparesSHA1(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.appimage")
	if err := os.WriteFile(file, []byte("build one"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte("build one"))
	local := hex.EncodeToString(sum[:])
	remote := local
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app.zsync":
			fmt.Fprintf(w, "zsync: 0.6.2\nFilename: App-Linux.AppImage\nSHA-1: %s\n\n", remote)
		case "/o/r/releases/latest/download/App-x86_64.AppImage.zsync":
			http.Redirect(w, r, "/o/r/releases/download/v2.1.0/App-x86_64.AppImage.zsync", http.StatusFound)
		case "/o/r/releases/download/v2.1.0/App-x86_64.AppImage.zsync":
			http.Redirect(w, r, "/app.zsync", http.StatusFound)
		case "/repos/o/r/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v2.1.0","assets":[{"name":"App-x86_64.AppImage.zsync","browser_download_url":%q}]}`, "http://"+r.Host+"/app.zsync")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer appimage.SetAPIBase(srv.URL)()
	defer appimage.SetGitHubBase(srv.URL)()

	for _, info := range []string{
		"zsync|" + srv.URL + "/app.zsync",
		"gh-releases-zsync|o|r|latest|App-*.AppImage.zsync",
		"gh-releases-zsync|o|r|latest|App-x86_64.AppImage.zsync",
	} {
		remote = local
		p := manager.Pkg{Version: "2.0.0", Meta: map[string]string{"path": file}}
		if err := appimage.CheckEmbedded(t.Context(), t.TempDir(), &p, info); err != nil || p.Meta["pending"] != "" {
			t.Fatalf("%s same hash: %v, %+v", info, err, p.Meta)
		}
		remote = "0000000000000000000000000000000000000000"
		if err := appimage.CheckEmbedded(t.Context(), t.TempDir(), &p, info); err != nil || p.Meta["pending"] == "" {
			t.Fatalf("%s new hash: %v, %+v", info, err, p.Meta)
		}
		if info[0] == 'g' && p.Meta["next"] != "2.1.0" {
			t.Errorf("tag version = %q", p.Meta["next"])
		}
	}
}
