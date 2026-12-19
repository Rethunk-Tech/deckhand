package npmreg

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

func TestScopedRegistryAndBearerFromNpmrc(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"dist-tags":{"latest":"1.2.0"},"versions":{"1.2.0":{}}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	host := srv.Listener.Addr().String()
	t.Setenv("DH_TOK", "sekret")
	user, global := filepath.Join(dir, "user"), filepath.Join(dir, "global")
	if err := os.WriteFile(user, []byte("//"+host+"/:_authToken=${DH_TOK}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte("@sc:registry=http://"+host+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []string{user, global}
	reg := RegistryFor(PkgJSON{}, "@sc/pkg", files...)
	if reg != "http://"+host {
		t.Fatalf("registry %q", reg)
	}
	auth := Auth(t.Context(), reg, files...)
	if auth != "Bearer sekret" {
		t.Fatal("token from npmrc not sent as Bearer")
	}
	rel, err := Release(t.Context(), &manager.Cache{}, reg, auth, "@sc/pkg", "1.0.0", "")
	if err != nil || got != "Bearer sekret" || rel.Overall != "1.2.0" {
		t.Fatalf("rel %+v err %v header %q", rel, err, got)
	}
	if Auth(t.Context(), reg) != "" {
		t.Fatal("no npmrc must send no auth")
	}
}
