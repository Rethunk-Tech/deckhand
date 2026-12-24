package install_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/hold"
	"github.com/Rethunk-Tech/deckhand/internal/install"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func exe(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyMissingToolsAreInstalledPastAMissingPrerequisite(t *testing.T) {
	home, path := t.TempDir(), t.TempDir()
	t.Setenv("PATH", path)
	for _, v := range []string{"GOBIN", "UV_TOOL_BIN_DIR", "XDG_BIN_HOME", "BUN_INSTALL_BIN", "CARGO_HOME", "CARGO_INSTALL_ROOT", "BUN_INSTALL"} {
		t.Setenv(v, "")
	}
	exe(t, filepath.Join(path, "go"))
	exe(t, filepath.Join(path, "here"))
	exe(t, filepath.Join(home, ".local", "bin", "offpath"))
	var ran []string
	o := install.Options{
		Home:  home,
		Holds: hold.File{Holds: []hold.Hold{{Tool: "held", Skip: true}}},
		Exec: func(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
			if args[0] != "env" {
				ran = append(ran, name+" "+strings.Join(args, " "))
				exe(t, filepath.Join(path, "want"))
			}
			return "", nil
		},
	}
	list := map[string]tools.Install{
		"here": {Go: "x/here"}, "offpath": {Go: "x/offpath"}, "held": {Go: "x/held"},
		"nouv": {UV: "nouv"}, "want": {Go: "x/want"}, "wrongname": {Go: "x/other"},
	}
	var out strings.Builder
	o.DryRun = true
	if n := install.Run(t.Context(), &out, list, o); n != 3 || len(ran) != 0 {
		t.Fatalf("dry run: missing %d, ran %v\n%s", n, ran, out.String())
	}
	out.Reset()
	o.DryRun = false
	n := install.Run(t.Context(), &out, list, o)
	if got := strings.Join(ran, ";"); n != 2 || got != "go install x/want@latest;go install x/other@latest" {
		t.Fatalf("missing %d, ran %q\n%s", n, got, out.String())
	}
	for _, want := range []string{"want: installed\n", "nouv: needs uv; get it with: curl", "wrongname: failed", "held: held", "offpath: present at"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
