package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitHubAuthPrefersKeyringLoginAndRunsOnce(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	script := `#!/bin/sh
echo 1 >> "$GHCOUNT"
if [ -z "$GITHUB_TOKEN" ] && [ -z "$GH_TOKEN" ]; then
  echo keyring
  exit 0
fi
echo envtoken
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GHCOUNT", count)
	t.Setenv("GITHUB_TOKEN", "narrow")
	t.Setenv("GH_TOKEN", "narrow")
	if got := GitHubAuth(t.Context()); got != "Bearer keyring" {
		t.Fatalf("GitHubAuth = %q", got)
	}
	if GitHubAuth(t.Context()) != "Bearer keyring" {
		t.Fatal("memoised value changed")
	}
	b, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(b); n != 2 { // one "1\n"
		t.Errorf("gh ran %d times", n)
	}
}
