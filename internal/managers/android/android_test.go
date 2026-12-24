package android_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/android"
)

const cmdline = "cmdline-tools;latest"

func rp(path, maj, mic, pre, ch, sum, url string) string {
	return fmt.Sprintf(`<remotePackage path="%s"><revision><major>%s</major><minor>0</minor><micro>%s</micro>%s</revision>
<channelRef ref="%s"/><archives><archive><complete><checksum type="sha1">%s</checksum><url>%s</url></complete><host-os>linux</host-os></archive></archives></remotePackage>`,
		path, maj, mic, pre, ch, sum, url)
}

func fixtureZip(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range map[string]string{
		"cmdline-tools/source.properties": "Pkg.Revision=24.0\n",
		"cmdline-tools/bin/sdkmanager":    "#!/bin/sh\n",
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return b.Bytes()
}

func write(t *testing.T, root, dir, props string) {
	t.Helper()
	p := filepath.Join(root, dir)
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "source.properties"), []byte(props), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReportAndBootstrap(t *testing.T) {
	zipBytes := fixtureZip(t)
	sum := sha1.Sum(zipBytes)
	manifest := "<root>" +
		rp("platform-tools", "37", "4", "", "channel-0", "x", "pt.zip") +
		rp("platform-tools", "38", "0", "", "channel-2", "x", "dev.zip") + // other channel: ignored
		rp("build-tools;37.0.0", "37", "0", "", "channel-0", "x", "bt.zip") +
		rp("build-tools;38.0.0", "38", "0", "<preview>1</preview>", "channel-0", "x", "bt2.zip") + // preview: ignored
		rp("cmdline-tools;latest", "24", "", "", "channel-0", hex.EncodeToString(sum[:]), "cl.zip") + "</root>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repository2-3.xml" {
			_, _ = w.Write([]byte(manifest))
			return
		}
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()
	defer android.SetRepoBase(srv.URL + "/")()

	root := t.TempDir()
	write(t, root, "platform-tools", "Pkg.UserSrc=false\nPkg.Revision=37.0.0\n")
	write(t, root, "build-tools/36.0.0", "Pkg.Revision = 36.0.0\n")
	write(t, root, "system-images/android-36/google_apis/x86_64", "Pkg.Revision=1\n")
	if err := os.MkdirAll(filepath.Join(root, "cmdline-tools", "latest", "bin"), 0o750); err != nil {
		t.Fatal(err)
	}
	m := android.NewAt(root)
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]manager.Pkg{}
	for _, p := range pkgs {
		byName[p.Name] = p
	}
	if len(pkgs) != 4 || byName["build-tools;36.0.0"].Version != "36.0.0" || byName["system-images;android-36;google_apis;x86_64"].Version != "1" || byName[cmdline].Version != "none" {
		t.Fatalf("Installed = %+v", pkgs)
	}
	if rel, err := m.Latest(t.Context(), byName["platform-tools"], ""); err != nil || !rel.Outdated || rel.Target != "37.0.4" {
		t.Errorf("platform-tools = %+v, %v", rel, err)
	}
	if rel, _ := m.Latest(t.Context(), byName["build-tools;36.0.0"], ""); rel.Outdated || rel.Note == "" {
		t.Errorf("build-tools = %+v", rel)
	}
	if _, err := m.Update(t.Context(), byName["platform-tools"], ""); err == nil {
		t.Error("platform-tools update without sdkmanager must fail")
	}
	if _, err := m.Update(t.Context(), byName[cmdline], ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "cmdline-tools", "latest", "bin", "sdkmanager")); err != nil {
		t.Errorf("sdkmanager not installed: %v", err)
	}
	bin := filepath.Join(root, "cmdline-tools", "latest", "bin")
	_ = os.Remove(filepath.Join(bin, "sdkmanager"))
	if err := os.WriteFile(filepath.Join(bin, "sdkmanager"), []byte("#!/bin/sh\necho sdkmanager \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := m.Update(t.Context(), byName["platform-tools"], ""); err != nil || !strings.Contains(out, "sdkmanager --sdk_root="+root+" --install platform-tools") {
		t.Errorf("sdkmanager fallback = %q, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(bin, "android"), []byte("#!/bin/sh\necho android \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := m.Update(t.Context(), byName["build-tools;36.0.0"], ""); err != nil || !strings.Contains(out, "android sdk --sdk="+root+" install build-tools/36.0.0") {
		t.Errorf("android argv = %q, %v", out, err)
	}
	pkgs, _ = m.Installed(t.Context())
	for _, p := range pkgs {
		if p.Name == cmdline && p.Version != "24.0" {
			t.Errorf("cmdline-tools version = %q", p.Version)
		}
	}

	manifest = "<root>" + rp("cmdline-tools;latest", "24", "", "", "channel-0", "deadbeef", "cl.zip") + "</root>"
	if _, err := android.NewAt(t.TempDir()).Update(t.Context(), manager.Pkg{Name: cmdline}, ""); err == nil {
		t.Error("sha1 mismatch must fail")
	}
}

func TestInstalledSkipsLeftoverBootstrapDirs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "platform-tools", "Pkg.Revision=38.0.0\n")
	write(t, root, "cmdline-tools/.deckhand-123/out/cmdline-tools", "Pkg.Revision=1\n")
	pkgs, err := android.NewAt(root).Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if strings.Contains(p.Name, ".deckhand-") {
			t.Fatalf("leftover listed: %+v", pkgs)
		}
	}
}

func TestBootstrapDownloadHonoursDeadline(t *testing.T) {
	manifest := "<root>" + rp("cmdline-tools;latest", "24", "", "", "channel-0", "deadbeef", "cl.zip") + "</root>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repository2-3.xml" {
			_, _ = w.Write([]byte(manifest))
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	defer android.SetRepoBase(srv.URL + "/")()
	defer android.SetDownloadTimeout(50 * time.Millisecond)()
	if _, err := android.NewAt(t.TempDir()).Update(t.Context(), manager.Pkg{Name: cmdline}, ""); err == nil {
		t.Fatal("stalled download must fail")
	}
}
