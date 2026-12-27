package uv

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGitHubToolFollowsReleases(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("UV_TOOL_DIR", filepath.Join(home, "tools"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/releases" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name":"v0.31.0","prerelease":true},{"tag_name":"v0.30.0"},{"tag_name":"v0.29.1"},{"tag_name":"nightly"}]`))
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })

	m := New()
	pkgs := m.Parse("r v0.29.0 [required:  git+https://github.com/o/r]\n- r\n" +
		"tagged v0.29.0 [required:  git+https://github.com/o/r@v0.29.0]\n- tagged\n" +
		"branch v1.0 [required:  git+https://github.com/o/r@main]\n- branch\n" +
		"sub v1.0 [required:  git+https://github.com/o/r#subdirectory=py]\n- sub\n" +
		"bare v1.0 [required:  git+https://github.com/o/none.git]\n- bare\n")
	if len(pkgs) != 5 {
		t.Fatalf("pkgs = %+v", pkgs)
	}
	for i, want := range [][]string{nil, {"pinned"}, {"untracked"}, {"untracked"}, nil} {
		if !slices.Equal(pkgs[i].Flags, want) {
			t.Errorf("%s flags = %v, want %v", pkgs[i].Name, pkgs[i].Flags, want)
		}
	}

	rel, err := m.Latest(t.Context(), pkgs[0], "0.30.dev0")
	if err != nil || rel.Target != "0.29.1" || rel.Overall != "0.30.0" {
		t.Errorf("latest = %+v, %v", rel, err)
	}
	if rel, err := m.Latest(t.Context(), pkgs[4], ""); err != nil || !slices.Contains(rel.Flags, "untracked") {
		t.Errorf("no releases: %+v, %v", rel, err)
	}

	dir := filepath.Join(home, "tools", "r")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	receipt := "[tool]\nrequirements = [{ name = \"r\", git = \"https://github.com/o/r\" }]\n"
	if err := os.WriteFile(filepath.Join(dir, "uv-receipt.toml"), []byte(receipt), 0o600); err != nil {
		t.Fatal(err)
	}
	pkgs[0].Meta["tag"] = "v0.29.1"
	args, err := m.UpdateArgs(pkgs[0], "0.29.1", "0.30.0")
	if got := strings.Join(args, " "); err != nil || got != "uv tool install -U r @ git+https://github.com/o/r@v0.29.1" {
		t.Errorf("args = %q, %v", got, err)
	}
}
