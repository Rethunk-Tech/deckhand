package gomgr_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/gitclone"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/gomgr"
)

func TestRetractedVersionsAreNotOffered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/example.com/r/@v/list":
			fmt.Fprint(w, "v1.0.0\nv1.1.0\n")
		case "/example.com/r/@v/v1.1.0.mod":
			fmt.Fprint(w, "module example.com/r\n\nretract v1.1.0\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := gomgr.ProxyURL
	gomgr.ProxyURL = srv.URL
	t.Cleanup(func() { gomgr.ProxyURL = old })
	rel, err := gomgr.New().Latest(t.Context(), manager.Pkg{Name: "example.com/r", Version: "v1.0.0"}, "")
	if err != nil || rel.Target != "v1.0.0" {
		t.Fatalf("Latest = %+v, %v (retracted v1.1.0 must not be offered)", rel, err)
	}
}

func TestIncompatibleMajorsDroppedUnlessInstalled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/example.com/m/@v/list":
			fmt.Fprint(w, "v1.0.0\nv1.1.0\nv2.0.0+incompatible\n")
		case "/example.com/m/@v/v1.1.0.mod":
			fmt.Fprint(w, "module example.com/m\n")
		case "/example.com/m/@v/v2.0.0+incompatible.mod":
			fmt.Fprint(w, "module example.com/m\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := gomgr.ProxyURL
	gomgr.ProxyURL = srv.URL
	t.Cleanup(func() { gomgr.ProxyURL = old })
	rel, err := gomgr.New().Latest(t.Context(), manager.Pkg{Name: "example.com/m", Version: "v1.0.0"}, "")
	if err != nil || rel.Target != "v1.1.0" {
		t.Fatalf("without +incompatible installed: %+v, %v", rel, err)
	}
	kept, err := gomgr.New().Latest(t.Context(), manager.Pkg{Name: "example.com/m", Version: "v2.0.0+incompatible"}, "")
	if err != nil || kept.Target != "v2.0.0+incompatible" {
		t.Fatalf("with +incompatible installed: %+v, %v", kept, err)
	}
}

func TestInstallPathMovesTheMajorSuffix(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ main, mod, target, want string }{
		{"github.com/a/b/cmd/x", "github.com/a/b", "v1.2.0", "github.com/a/b/cmd/x"},
		{"github.com/a/b/cmd/x", "github.com/a/b", "v2.0.0", "github.com/a/b/v2/cmd/x"},
		{"github.com/a/b/v2/cmd/x", "github.com/a/b/v2", "v3.1.0", "github.com/a/b/v3/cmd/x"},
		{"gopkg.in/x.v3/cmd/y", "gopkg.in/x.v3", "v3.1.0", "gopkg.in/x.v3/cmd/y"},
	} {
		if got := gomgr.InstallPath(c.main, c.mod, c.target); got != c.want {
			t.Errorf("InstallPath(%s) = %s, want %s", c.target, got, c.want)
		}
	}
}

func TestPrivateNestedModuleUsesSubdirTags(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	old := gitclone.GithubRoot
	gitclone.GithubRoot = root
	t.Cleanup(func() { gitclone.GithubRoot = old })
	dir := filepath.Join(root, "o", "mono")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q")
	run("-c", "user.email=t@t", "-c", "user.name=t", "commit", "--allow-empty", "-m", "i")
	run("tag", "v1.9.0")
	run("tag", "cli/v1.1.0")
	t.Setenv("GONOPROXY", "github.com/o/mono")
	m := gomgr.New()
	nested, err := m.Latest(t.Context(), manager.Pkg{Name: "github.com/o/mono/cli", Version: "v1.0.0"}, "")
	if err != nil || nested.Target != "v1.1.0" {
		t.Fatalf("nested Latest = %+v, %v", nested, err)
	}
	rootMod, err := m.Latest(t.Context(), manager.Pkg{Name: "github.com/o/mono", Version: "v1.0.0"}, "")
	if err != nil || rootMod.Target != "v1.9.0" {
		t.Fatalf("root Latest = %+v, %v", rootMod, err)
	}
}

func TestPrivatePrereleaseSeesNewerPrereleases(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	old := gitclone.GithubRoot
	gitclone.GithubRoot = root
	t.Cleanup(func() { gitclone.GithubRoot = old })
	dir := filepath.Join(root, "o", "priv")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q")
	run("-c", "user.email=t@t", "-c", "user.name=t", "commit", "--allow-empty", "-m", "i")
	run("tag", "v1.1.0")
	run("tag", "v1.2.0-rc.1")
	run("tag", "v1.2.0-rc.2")
	t.Setenv("GONOPROXY", "github.com/o/priv")
	rel, err := gomgr.New().Latest(t.Context(), manager.Pkg{Name: "github.com/o/priv", Version: "v1.2.0-rc.1"}, "")
	if err != nil || rel.Target != "v1.2.0-rc.2" {
		t.Fatalf("Latest = %+v, %v", rel, err)
	}
}

func TestPrivateFollowsGoGlobs(t *testing.T) {
	t.Setenv("GONOPROXY", "*.corp.test,github.com/o/priv-*")
	for mod, want := range map[string]bool{
		"git.corp.test/a/b": true, "github.com/o/priv-x/v2": true, "github.com/o/public": false,
	} {
		if got := gomgr.Private(t.Context(), mod); got != want {
			t.Errorf("private(%s) = %v", mod, got)
		}
	}
}

func TestInstalledAndLatestAgainstRealGo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	m := gomgr.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Name == "" || len(p.Bins) == 0 {
			t.Errorf("incomplete row %+v", p)
		}
	}
	if testing.Short() {
		return
	}
	// A public module with many releases; the proxy answers for it from anywhere.
	rel, err := m.Latest(t.Context(), manager.Pkg{Name: "golang.org/x/tools", Version: "v0.1.0"}, "v0.1.999999")
	if opErr := (*net.OpError)(nil); errors.As(err, &opErr) && opErr.Op == "dial" {
		t.Skip("registry unreachable: offline or network-isolated run")
	}
	if err != nil || rel.Target == "" || rel.Overall == "" {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}

func TestGoEnvIgnoresTheWorkingModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := gomgr.GoEnv(t.Context(), "GOMOD"); strings.HasPrefix(got, dir) {
		t.Errorf("GOMOD = %s, read the working module", got)
	}
}

func TestLowerKeepsTheOlderVersion(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ a, b, want string }{
		{"v0.30.0", "v0.29.1", "v0.29.1"}, {"v0.29.1", "v0.30.0", "v0.29.1"}, {"v1.0.0", "", ""},
	} {
		if got := gomgr.Lower(c.a, c.b); got != c.want {
			t.Errorf("Lower(%q,%q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

func TestInstallArgsKeepBuildTags(t *testing.T) {
	t.Parallel()
	p := manager.Pkg{Meta: map[string]string{"tags:x": "a,b"}}
	if got := strings.Join(gomgr.InstallArgs(p, "x", "m/x@v1"), " "); got != "install -tags=a,b m/x@v1" {
		t.Errorf("tagged = %q", got)
	}
	if got := strings.Join(gomgr.InstallArgs(p, "y", "m/y@v1"), " "); got != "install m/y@v1" {
		t.Errorf("untagged = %q", got)
	}
}
