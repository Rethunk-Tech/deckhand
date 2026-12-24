package aur_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/aur"
)

// fakeBin writes an executable shell script named name into dir.
func fakeBin(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledJudgesEachForeignPackageAgainstTheRPC(t *testing.T) {
	bin := t.TempDir()
	fakeBin(t, bin, "pacman", `printf 'old 1.0-1\ncur 2.0-1\ngone 1.0-1\n'`)
	// vercmp: -1 when $1 < $2, by plain string order, enough for these fixtures.
	fakeBin(t, bin, "vercmp", `if [ "$1" = "$2" ]; then echo 0; elif [ "$(printf '%s\n%s' "$1" "$2" | sort | head -1)" = "$1" ]; then echo -1; else echo 1; fi`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["arg[]"]; len(got) != 3 {
			t.Errorf("args = %v", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{
			{"Name": "old", "Version": "1.1-1"}, {"Name": "cur", "Version": "2.0-1"},
		}})
	}))
	defer srv.Close()
	old := aur.RPC
	aur.RPC = srv.URL
	defer func() { aur.RPC = old }()

	pkgs, err := aur.New().Installed(t.Context())
	if err != nil || len(pkgs) != 3 {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
	by := map[string]int{}
	for i, p := range pkgs {
		by[p.Name] = i
	}
	m := aur.New()
	if rel, _ := m.Latest(t.Context(), pkgs[by["old"]], ""); !rel.Outdated || rel.Overall != "1.1-1" {
		t.Errorf("old = %+v", rel)
	}
	if rel, _ := m.Latest(t.Context(), pkgs[by["cur"]], ""); rel.Outdated || rel.Overall != "2.0-1" {
		t.Errorf("cur = %+v", rel)
	}
	if g := pkgs[by["gone"]]; len(g.Flags) != 2 || g.Flags[1] != "not-in-aur" {
		t.Errorf("gone = %+v", g)
	}
}

func TestInstalledSplitsManyPackagesIntoShortRequests(t *testing.T) {
	bin := t.TempDir()
	fakeBin(t, bin, "pacman", `i=0; while [ $i -lt 250 ]; do echo "a-fairly-long-package-name-$i 1.0-1"; i=$((i+1)); done`)
	fakeBin(t, bin, "vercmp", "echo 0")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.RequestURI()) > 8000 {
			w.WriteHeader(http.StatusRequestURITooLong)
			return
		}
		var results []map[string]string
		for _, n := range r.URL.Query()["arg[]"] {
			results = append(results, map[string]string{"Name": n, "Version": "1.0-1"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer srv.Close()
	old := aur.RPC
	aur.RPC = srv.URL
	defer func() { aur.RPC = old }()

	pkgs, err := aur.New().Installed(t.Context())
	if err != nil || len(pkgs) != 250 {
		t.Fatalf("Installed = %d rows, %v", len(pkgs), err)
	}
	for _, p := range pkgs {
		if p.Meta["aur"] != "1.0-1" {
			t.Fatalf("%s was not looked up: %+v", p.Name, p)
		}
	}
}
