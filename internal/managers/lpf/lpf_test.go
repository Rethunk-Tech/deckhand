package lpf_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/lpf"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Every recipe builds 2.0-1; rpm -q reads the installed version from $FAKE/<name>.
func TestReportAndUpdate(t *testing.T) {
	dir := t.TempDir()
	for name, state := range map[string]string{"current": "OK", "stale": "failed", "never": "approve-wait", "eula": "approve-wait"} {
		write(t, filepath.Join(dir, "data", "packages", name, name+".spec"), "")
		write(t, filepath.Join(dir, "var", "packages", name, "state"), state+"\n")
	}
	write(t, filepath.Join(dir, "data", "packages", "eula", "eula", "eula.txt"), "terms")
	for name, v := range map[string]string{"current": "2.0-1", "stale": "1.0-1", "eula": "1.0-1"} {
		write(t, filepath.Join(dir, name), v+"\n")
	}
	write(t, filepath.Join(dir, "bin", "rpm"), "#!/bin/sh\nif [ \"$1\" = --specfile ]; then echo 2.0-1; else cat \"$FAKE/$4\"; fi\n")
	write(t, filepath.Join(dir, "bin", "setsid"), "#!/bin/sh\necho \"$*\"\n")
	t.Setenv("FAKE", dir)
	t.Setenv("LPF_DATA", filepath.Join(dir, "data"))
	t.Setenv("LPF_VAR", filepath.Join(dir, "var"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))

	m := lpf.New()
	pkgs, err := m.Installed(t.Context())
	if err != nil || len(pkgs) != 4 {
		t.Fatalf("Installed = %+v, %v", pkgs, err)
	}
	// Sorted by directory: current, eula, never, stale.
	for i, want := range []struct {
		outdated, info bool
		note           string
	}{{false, false, ""}, {true, false, "lpf state approve-wait"}, {true, true, "never built"}, {true, false, "lpf state failed; /usr/bin/sg"}} {
		p := pkgs[i]
		rel, _ := m.Latest(t.Context(), p, "")
		if rel.Outdated != want.outdated || (len(p.Flags) > 0) != want.info || !strings.Contains(p.Note, want.note) || rel.Target != "2.0-1" {
			t.Errorf("%s: %+v %+v", p.Name, p, rel)
		}
	}

	// The fake rebuild moves nothing, so the command is run and then reported as failed.
	out, err := m.Update(t.Context(), pkgs[3], "")
	if want := "-w /usr/bin/sg pkg-build -c PATH=/usr/bin:/usr/sbin exec /usr/bin/lpf -n update stale\n"; out != want || err == nil {
		t.Errorf("Update = %q, %v", out, err)
	}
	if out, err := m.Update(t.Context(), pkgs[1], ""); out != "" || err == nil || !strings.Contains(err.Error(), "licence") {
		t.Errorf("Update with a licence = %q, %v", out, err)
	}
}
