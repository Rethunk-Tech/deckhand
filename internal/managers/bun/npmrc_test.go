package bun_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/bun"
)

func TestLatestReadsTheUsersNpmrcWhateverBunInstallIs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"dist-tags":{"latest":"1.1.0"},"versions":{"1.0.0":{},"1.1.0":{}}}`)
	}))
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BUN_INSTALL", t.TempDir())
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte("@corp:registry="+srv.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := bun.New().Latest(t.Context(), manager.Pkg{Name: "@corp/x", Version: "1.0.0"}, "")
	if err != nil || rel.Overall != "1.1.0" {
		t.Fatalf("Latest = %+v, %v", rel, err)
	}
}
