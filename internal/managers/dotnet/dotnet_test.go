package dotnet_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/dotnet"
)

func TestCompareOrdersPrereleasesBySemver(t *testing.T) {
	t.Parallel()
	m := dotnet.New()
	if c, ok := m.Compare("2.0.0-preview.1", "2.0.0"); !ok || c >= 0 {
		t.Errorf("preview vs release = %d, %v", c, ok)
	}
	if c, ok := m.Compare("2.0.0-preview.1", "2.0.0-preview.2"); !ok || c >= 0 {
		t.Errorf("preview.1 vs preview.2 = %d, %v", c, ok)
	}
	if c, ok := m.Compare("11.1.0.9782-preview.1", "11.1.0.9782"); !ok || c >= 0 {
		t.Errorf("four-part preview = %d, %v", c, ok)
	}
}

func TestFourPartVersionsOrderNumerically(t *testing.T) {
	t.Parallel()
	m := dotnet.New()
	if c, ok := m.Compare("11.1.0.9782", "11.3.0.10298"); !ok || c >= 0 {
		t.Errorf("Compare = %d, %v", c, ok)
	}
	if got, _ := m.Ceiling("11.1.0.9782"); got != "11.999999.999999.999999" {
		t.Errorf("Ceiling = %s", got)
	}
	if got, ok := m.Ceiling("2.0.0-preview.1"); !ok || got != "2.999999.999999.999999" {
		t.Errorf("a prerelease has no ceiling, so its row stays unorderable: %s, %v", got, ok)
	}
	pkgs := m.Parse("Package Id      Version          Commands\n-----------------------------------------\ndocfx           2.78.5           docfx   \n")
	if len(pkgs) != 1 || pkgs[0].Name != "docfx" || pkgs[0].Bins[0] != "docfx" {
		t.Errorf("Parse = %+v", pkgs)
	}
}

func TestParseStripsTrailingCommaOnCommands(t *testing.T) {
	t.Parallel()
	pkgs := dotnet.New().Parse("Package Id      Version          Commands\n-----------------------------------------\nfoo             1.0.0            foo, foo-helper\n")
	if len(pkgs) != 1 || len(pkgs[0].Bins) != 2 || pkgs[0].Bins[0] != "foo" || pkgs[0].Bins[1] != "foo-helper" {
		t.Errorf("Parse = %+v", pkgs)
	}
}

func TestLatestDropsUnlistedAndPrereleasesAndKeepsTheCeiling(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/docfx/index.json":
			_, _ = io.WriteString(w, `{"items":[{"@id":"`+srv.URL+`/page1"},{"@id":"x","items":[
				{"catalogEntry":{"version":"3.0.0-preview.1","listed":true}},
				{"catalogEntry":{"version":"3.1.0+build","listed":true}},
				{"catalogEntry":{"version":"3.2.0","listed":false}}]}]}`)
		case "/page1":
			_, _ = io.WriteString(w, `{"items":[{"catalogEntry":{"version":"2.78.5"}},{"catalogEntry":{"version":"2.79.0","listed":true}},
				{"catalogEntry":{"version":"2.80.0","listed":false}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := dotnet.Registration
	dotnet.Registration = srv.URL
	defer func() { dotnet.Registration = old }()
	m := dotnet.New()
	p := manager.Pkg{Name: "DocFX", Version: "2.78.5"}
	rel, err := m.Latest(t.Context(), p, "2.999999.999999.999999")
	if err != nil || rel.Target != "2.79.0" || rel.Overall != "3.1.0" {
		t.Fatalf("Latest = %+v, %v", rel, err)
	}
}
