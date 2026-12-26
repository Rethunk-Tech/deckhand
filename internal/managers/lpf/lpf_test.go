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
	t.Setenv("DISPLAY", ":0")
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

	// The fake sg accepts for every package but "stale", which it declines.
	write(t, filepath.Join(dir, "bin", "sg"), "#!/bin/sh\necho \"$3\" >>\"$FAKE/ran\"\nn=${3##* }\n[ $n = stale ] && exit 1\necho 2.0-1 >\"$FAKE/$n\"\n")
	m := lpf.New()
	m.SG, m.Terminal = filepath.Join(dir, "bin", "sg"), func() bool { return false }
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
	if want := "-w " + m.SG + " pkg-build -c PATH=/usr/bin:/usr/sbin exec /usr/bin/lpf -n update stale\n"; out != want || err == nil {
		t.Errorf("Update = %q, %v", out, err)
	}
	if out, err := m.Update(t.Context(), pkgs[1], ""); out != "" || err == nil || !strings.Contains(err.Error(), "licence") {
		t.Errorf("Update with a licence = %q, %v", out, err)
	}

	// A terminal without DISPLAY stays unattended.
	m.Terminal = func() bool { return true }
	t.Setenv("DISPLAY", "")
	if _, err := m.Update(t.Context(), pkgs[1], ""); err == nil || !strings.Contains(err.Error(), "licence") {
		t.Errorf("Update without DISPLAY = %v", err)
	}

	// Interactive: licensed and unlicensed both run lpf with its dialogs; a decline fails.
	t.Setenv("DISPLAY", ":0")
	for _, p := range []int{1, 0} {
		if _, err := m.Update(t.Context(), pkgs[p], ""); err != nil {
			t.Errorf("interactive %s: %v", pkgs[p].Name, err)
		}
	}
	if _, err := m.Update(t.Context(), pkgs[3], ""); err == nil || !strings.Contains(err.Error(), "run: /usr/bin/sg") {
		t.Errorf("declined = %v", err)
	}
	ran, _ := os.ReadFile(filepath.Join(dir, "ran"))
	const lpfUpdate = "PATH=/usr/bin:/usr/sbin exec /usr/bin/lpf update "
	if want := lpfUpdate + "eula\n" + lpfUpdate + "current\n" + lpfUpdate + "stale\n"; string(ran) != want {
		t.Errorf("ran %q", ran)
	}
}
