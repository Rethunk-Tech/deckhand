package install_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/install"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func fakeHome(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	for _, v := range []string{"GOBIN", "GOPATH", "UV_TOOL_BIN_DIR", "XDG_BIN_HOME", "BUN_INSTALL_BIN", "BUN_INSTALL", "CARGO_HOME", "CARGO_INSTALL_ROOT"} {
		t.Setenv(v, "")
	}
	t.Setenv("PATH", filepath.Join(home, ".local", "bin")+":/usr/bin:/bin")
	return home
}

func serving(script string) func(context.Context, string) (io.ReadCloser, error) {
	return func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(script)), nil
	}
}

func events(t *testing.T, out string) (got []map[string]any) {
	t.Helper()
	for line := range strings.Lines(out) {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		got = append(got, e)
	}
	return got
}

func TestScriptInstallNeedsABinaryThatPrintsAVersion(t *testing.T) {
	home := fakeHome(t)
	list := map[string]tools.Install{"tool": {Script: "https://maker.example/i.sh"}}
	run := func(ctx context.Context, script string) (int, []map[string]any) {
		var out strings.Builder
		n := install.Run(ctx, &out, list, install.Options{Home: home, JSON: true, Fetch: serving(script)})
		return n, events(t, out.String())
	}
	reason := func(e []map[string]any) string { s, _ := e[len(e)-1]["reason"].(string); return s }
	if n, e := run(t.Context(), "<html>"); n != 1 || !strings.Contains(reason(e), "did not serve a script") {
		t.Fatalf("html: %d %v", n, e)
	}
	if n, e := run(t.Context(), "#!/bin/sh\ntrue\n"); n != 1 || !strings.Contains(reason(e), "left no working tool") {
		t.Fatalf("no binary: %d %v", n, e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	// The child outlives its shell unless the whole session is killed.
	if n, e := run(ctx, "#!/bin/sh\nsleep 60 & wait\n"); n != 1 || !strings.Contains(reason(e), "ran out of time") {
		t.Fatalf("hung: %d %v", n, e)
	}
	n, e := run(t.Context(), "#!/bin/bash\necho fetching\nmkdir -p ~/.local/bin\nprintf '#!/bin/sh\\necho 1.2.3\\n' > ~/.local/bin/tool\nchmod +x ~/.local/bin/tool\n")
	if n != 0 || e[0]["event"] != "start" || e[1]["message"] != "fetching" || e[len(e)-1]["event"] != "done" {
		t.Fatalf("good: %d %v", n, e)
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".cache", "deckhand", "*")); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestGrokInstallerCannotTakeCursorsNamesAndIsNotCursor(t *testing.T) {
	home := fakeHome(t)
	bin := filepath.Join(home, ".local", "bin")
	cursor := filepath.Join(home, ".local", "share", "cursor-agent", "cursor-agent")
	exe(t, cursor)
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cursor, filepath.Join(bin, "agent")); err != nil {
		t.Fatal(err)
	}
	all := tools.Builtins()
	script := "#!/bin/sh\nmkdir -p ~/.grok/bin\nprintf '#!/bin/sh\\necho grok 1.0.0\\n' > ~/.grok/bin/grok\nchmod +x ~/.grok/bin/grok\n" +
		"ln -sf ~/.grok/bin/grok ~/.local/bin/agent\nln -sf ~/.grok/bin/grok ~/.local/bin/grok\n"
	var out strings.Builder
	o := install.Options{Home: home, Fetch: serving(script)}
	if n := install.Run(t.Context(), &out, map[string]tools.Install{"grok": all["grok"]}, o); n != 0 {
		t.Fatalf("grok: %d %s", n, out.String())
	}
	if got, err := os.Readlink(filepath.Join(bin, "agent")); got != cursor {
		t.Fatalf("agent is %s, %v\n%s", got, err, out.String())
	}
	if err := os.Symlink(filepath.Join(home, ".grok", "bin", "grok"), filepath.Join(bin, "cursor-agent")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	o.DryRun = true
	if n := install.Run(t.Context(), &out, map[string]tools.Install{"cursor-agent": all["cursor-agent"]}, o); n != 1 {
		t.Fatalf("Grok's cursor-agent counted as Cursor's: %s", out.String())
	}
}

func TestSystemPackagesAreOneListAndSourcesFallBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	ran := false
	o := install.Options{Home: home, JSON: true, Exec: func(context.Context, string, []string, string, ...string) (string, error) {
		ran = true
		return "", nil
	}}
	list := map[string]tools.Install{
		"one":    {Sources: []tools.Install{{Go: "x/one"}, {DNF: "one-pkg", APT: "one-pkg"}}},
		"two":    {DNF: "two-pkg", APT: "two-pkg"},
		"locked": {Script: "https://maker.example/i.sh", Prefix: filepath.Join(home, "absent")},
	}
	var out strings.Builder
	n := install.Run(t.Context(), &out, list, o)
	e := events(t, out.String())
	last := e[len(e)-1]
	cmds, _ := last["commands"].(map[string]any)
	if n != 3 || ran || last["event"] != "packages" || cmds["dnf"] != "sudo dnf install -y one-pkg two-pkg" {
		t.Fatalf("%d ran=%v %s", n, ran, out.String())
	}
	if !strings.Contains(out.String(), "sudo install -d -o") {
		t.Fatalf("no root step for the prefix: %s", out.String())
	}
}

func TestAKnownEntrysVersionIsNotItsLibrarys(t *testing.T) {
	home := fakeHome(t)
	var out strings.Builder
	script := "#!/bin/sh\nmkdir -p ~/.local/bin\nprintf '#!/bin/sh\\necho Go: go1.99.0\\necho agy 1.2.3 libfoo/9.9\\necho PCRE2 10.43\\n' > ~/.local/bin/agy\nchmod +x ~/.local/bin/agy\n"
	n := install.Run(t.Context(), &out, map[string]tools.Install{"agy": tools.Builtins()["agy"]},
		install.Options{Home: home, JSON: true, Fetch: serving(script)})
	e := events(t, out.String())
	if n != 0 || e[len(e)-1]["version"] != "1.2.3" {
		t.Fatalf("%d %s", n, out.String())
	}
}
