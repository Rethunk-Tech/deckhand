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

func TestCheckEmbeddedKeepsAPrereleaseTag(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.appimage")
	if err := os.WriteFile(file, []byte("build"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := "0000000000000000000000000000000000000000"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app.zsync":
			fmt.Fprintf(w, "zsync: 0.6.2\nFilename: App-Linux.AppImage\nSHA-1: %s\n\n", remote)
		case "/o/r/releases/latest/download/App-x86_64.AppImage.zsync":
			http.Redirect(w, r, "/o/r/releases/download/v2.0.0-beta.3/App-x86_64.AppImage.zsync", http.StatusFound)
		case "/o/r/releases/download/v2.0.0-beta.3/App-x86_64.AppImage.zsync":
			http.Redirect(w, r, "/app.zsync", http.StatusFound)
		case "/repos/o/r/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v2.0.0-beta.3","assets":[{"name":"App-x86_64.AppImage.zsync","browser_download_url":%q}]}`, "http://"+r.Host+"/app.zsync")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer appimage.SetAPIBase(srv.URL)()
	defer appimage.SetGitHubBase(srv.URL)()
	p := manager.Pkg{Version: "2.0.0-beta.3", Meta: map[string]string{"path": file}}
	if err := appimage.CheckEmbedded(t.Context(), t.TempDir(), &p, "gh-releases-zsync|o|r|latest|App-x86_64.AppImage.zsync"); err != nil {
		t.Fatal(err)
	}
	if p.Meta["next"] != "2.0.0-beta.3" {
		t.Errorf("tag version = %q", p.Meta["next"])
	}
}

// The direct listing reads the same rows GearLever's --list-installed prints.
func TestListInstalledReadsGearLeverFiles(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	apps := filepath.Join(home, "Apps")
	desk := filepath.Join(home, ".local", "share", "applications")
	keyfile := filepath.Join(home, ".var", "app", "it.mijorus.gearlever", "config", "glib-2.0", "settings")
	for _, d := range []string{apps, desk, keyfile} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(keyfile, "keyfile"), "[it/mijorus/gearlever]\nappimages-default-folder='"+apps+"'\n")
	img := filepath.Join(apps, "tool.appimage")
	write(img, "\x7fELF\x02\x01\x01\x00AI\x02rest")
	write(filepath.Join(apps, "plain"), "\x7fELF\x02\x01\x01\x00\x00\x00\x00")
	write(filepath.Join(desk, "tool.desktop"), "[Desktop Entry]\nName=My Tool\nTryExec="+img+"\nX-AppImage-Version=1.2.3\n[Desktop Action x]\nName=Other\n")
	write(filepath.Join(desk, "plain.desktop"), "[Desktop Entry]\nName=Plain\nTryExec="+filepath.Join(apps, "plain")+"\n")
	out, err := appimage.ListInstalled(home)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := appimage.Parse(out, "")
	if len(pkgs) != 1 || pkgs[0].Version != "1.2.3" || pkgs[0].Note != "My Tool: GearLever has no update source" || pkgs[0].Meta["path"] != img {
		t.Fatalf("got %q -> %+v", out, pkgs)
	}
}

func TestListInstalledKeepsTildeInsideAFolderName(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	apps := filepath.Join(home, "a~b")
	desk := filepath.Join(home, ".local", "share", "applications")
	keyfile := filepath.Join(home, ".var", "app", "it.mijorus.gearlever", "config", "glib-2.0", "settings")
	for _, d := range []string{apps, desk, keyfile} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(keyfile, "keyfile"), "[it/mijorus/gearlever]\nappimages-default-folder='"+apps+"'\nmanage-files-outside-default-folder=false\n")
	img := filepath.Join(apps, "tool.appimage")
	write(img, "\x7fELF\x02\x01\x01\x00AI\x02rest")
	write(filepath.Join(desk, "tool.desktop"), "[Desktop Entry]\nName=Tilde\nTryExec="+img+"\nX-AppImage-Version=1.0.0\n")
	out, err := appimage.ListInstalled(home)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := appimage.Parse(out, "")
	if len(pkgs) != 1 || pkgs[0].Meta["path"] != img {
		t.Fatalf("got %q -> %+v", out, pkgs)
	}
}
