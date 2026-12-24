package npm_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/npm"
)

func TestPrefixesFollowPathAndSkipOtherManagersTrees(t *testing.T) {
	root := t.TempDir()
	mine, brewed := filepath.Join(root, "mine"), filepath.Join(root, "brew")
	for _, p := range []string{mine, brewed} {
		if err := os.MkdirAll(filepath.Join(p, "bin"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(p, "lib", "node_modules", "pkg"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	pj := `{"name":"pkg","version":"1.2.3","bin":{"pk":"x.js"}}`
	if err := os.WriteFile(filepath.Join(mine, "lib", "node_modules", "pkg", "package.json"), []byte(pj), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(mine, "bin")+":"+filepath.Join(brewed, "bin"))
	m := npm.New(func() []string { return []string{brewed} })
	if got := m.Prefixes(); len(got) != 1 || got[0] != filepath.Join(mine, "lib", "node_modules") {
		t.Fatalf("Prefixes = %v", got)
	}
	// brew's keg ships npm; a user-installed global in brew's prefix is npm's.
	for _, n := range []string{"npm", "other"} {
		d := filepath.Join(brewed, "lib", "node_modules", n)
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "package.json"), []byte(`{"name":"`+n+`","version":"9.0.0"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
	for _, p := range pkgs {
		if p.Name == "npm" {
			t.Errorf("brew's npm listed: %+v", p)
		}
		if p.Name == "pkg" && (p.Version != "1.2.3" || p.Bins[0] != "pk") {
			t.Errorf("pkg = %+v", p)
		}
	}
	if err := os.Symlink(filepath.Join(mine, "lib", "node_modules", "pkg"), filepath.Join(mine, "lib", "node_modules", "linked")); err != nil {
		t.Fatal(err)
	}
	pkgs, err = m.Installed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if got := slices.Contains(p.Flags, "untracked"); got != (p.Name == "linked") {
			t.Errorf("%s flags = %v", p.Name, p.Flags)
		}
	}
}

func TestUpdateUnscopedPublishConfigPassesRegistry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	rec := filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >" + rec + "\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	pre := filepath.Join(home, "pre")
	pkgdir := filepath.Join(pre, "lib", "node_modules", "inhouse")
	if err := os.MkdirAll(pkgdir, 0o750); err != nil {
		t.Fatal(err)
	}
	pj := `{"name":"inhouse","version":"1.0.0","publishConfig":{"registry":"https://npm.corp.example"}}`
	if err := os.WriteFile(filepath.Join(pkgdir, "package.json"), []byte(pj), 0o600); err != nil {
		t.Fatal(err)
	}
	p := manager.Pkg{Name: "inhouse", Meta: map[string]string{
		"pkgjson": filepath.Join(pkgdir, "package.json"), "prefix": pre,
	}}
	if _, err := npm.New(nil).Update(t.Context(), p, "2.0.0"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "--registry\nhttps://npm.corp.example\n") || !strings.Contains(got, "inhouse@2.0.0\n") {
		t.Fatalf("argv:\n%s", got)
	}
}

func TestScopedUserconfig(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte("//registry.npmjs.org/:_authToken=x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := npm.ScopedUserconfig(home, "@o", "https://npm.pkg.github.com", "Bearer t1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(f) }()
	b, _ := os.ReadFile(f)
	want := "//registry.npmjs.org/:_authToken=x\n@o:registry=https://npm.pkg.github.com/\n//npm.pkg.github.com/:_authToken=t1\n"
	if st, _ := os.Stat(f); string(b) != want || st.Mode().Perm() != 0o600 {
		t.Errorf("rc = %q mode %v", b, st.Mode())
	}
}
