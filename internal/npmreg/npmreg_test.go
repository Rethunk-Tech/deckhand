package npmreg

import (
	"encoding/json"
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

func FuzzReadAndBinNames(f *testing.F) {
	for _, seed := range []string{
		`{"name":"x","version":"1.0.0","bin":{"a":"a.js","b":"b.js"}}`,
		`{"bin":"cli.js","publishConfig":{"registry":"https://r.example/"}}`,
		`{"bin":42}`, `[]`, ``, `{`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		path := filepath.Join(t.TempDir(), "package.json")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		pj := Read(path)
		BinNames(pj, "@s/pkg")
		RegistryFor(pj, "@s/pkg")
	})
}

func FuzzFilter(f *testing.F) {
	f.Add(`{"1.0.0":{},"2.0.0-rc.1":{},"x":null}`, "1.5.0", "1.0.0")
	f.Add(`{}`, "", "")
	f.Fuzz(func(t *testing.T, versions, latest, installed string) {
		var all map[string]json.RawMessage
		if json.Unmarshal([]byte(versions), &all) != nil {
			return
		}
		Filter(all, latest, installed)
	})
}
