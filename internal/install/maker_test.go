package install_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	// A run that left something missing ends with `needed`, after the `failed` line.
	reason := func(e []map[string]any) string { s, _ := e[len(e)-2]["reason"].(string); return s }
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
	o.JSON = true
	if err := install.List(t.Context(), &out, map[string]tools.Install{"cursor-agent": all["cursor-agent"]}, o); err != nil || !strings.Contains(out.String(), `"wrong_maker":true`) {
		t.Fatalf("list: %v %s", err, out.String())
	}
	out.Reset()
	o.JSON, o.DryRun = false, true
	if n := install.Run(t.Context(), &out, map[string]tools.Install{"cursor-agent": all["cursor-agent"]}, o); n != 1 {
		t.Fatalf("Grok's cursor-agent counted as Cursor's: %s", out.String())
	}
	// Debian's grok, first on PATH, is not Grok Build, which is found behind it.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "grok"), []byte("#!/bin/sh\necho grok 1.20110708.1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", other+":/usr/bin:/bin")
	out.Reset()
	o.JSON = true
	if err := install.List(t.Context(), &out, map[string]tools.Install{"grok": all["grok"]}, o); err != nil || !strings.Contains(out.String(), `"version":"1.0.0"`) {
		t.Fatalf("behind Debian's: %v %s", err, out.String())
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
	if n != 3 || ran || last["event"] != "needed" || !strings.HasPrefix(fmt.Sprint(cmds["dnf"]), "sudo dnf install -y one-pkg two-pkg && sudo install -d ") {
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

func TestShellSetupIsAddedOnceAndKeepsWhatIsThere(t *testing.T) {
	home := fakeHome(t)
	rc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rc, []byte("alias mine=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	o := install.Options{Home: home, Terminal: true}
	var out strings.Builder
	install.Run(t.Context(), &out, nil, o)
	first := read(".bashrc")
	edited := filepath.Join(home, ".config", "deckhand", "shell", "terminal.sh")
	if err := os.WriteFile(edited, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	install.Run(t.Context(), &out, nil, o)
	if !strings.HasPrefix(first, "alias mine=true\n") || read(".bashrc") != first || strings.Count(first, "terminal.sh") != 2 ||
		!strings.Contains(read(".profile"), "path.sh") || strings.Contains(read(".profile"), "terminal.sh") ||
		read(".config/deckhand/shell/terminal.sh") != "mine\n" {
		t.Fatalf("%q\n%q\n%s", first, read(".profile"), out.String())
	}
}

func TestASummedDownloadMustMatchItsPublishedChecksum(t *testing.T) {
	home := fakeHome(t)
	script := "#!/bin/sh\nmkdir -p ~/.local/bin\ncp \"$0\" ~/.local/bin/tool\n"
	sum := sha256.Sum256([]byte(script))
	published := strings.Repeat("0", 64)
	fetch := func(_ context.Context, url string) (io.ReadCloser, error) {
		if strings.HasSuffix(url, ".sha256") {
			return io.NopCloser(strings.NewReader(published + " *tool-init\n")), nil
		}
		return io.NopCloser(strings.NewReader(script)), nil
	}
	list := map[string]tools.Install{"tool": {Summed: "https://maker.example/tool-init"}}
	var out strings.Builder
	o := install.Options{Home: home, Fetch: fetch}
	if n := install.Run(t.Context(), &out, list, o); n != 1 || !strings.Contains(out.String(), "checksum mismatch") {
		t.Fatalf("mismatch: %d %s", n, out.String())
	}
	published = hex.EncodeToString(sum[:])
	if n := install.Run(t.Context(), &out, list, o); n != 0 {
		t.Fatalf("%d %s", n, out.String())
	}
}

// Debian's apt `yq` is another program, and stays ahead of Homebrew's folders on PATH.
func TestDebiansYqIsNotMikeFarahs(t *testing.T) {
	home := fakeHome(t)
	other := t.TempDir()
	for dir, says := range map[string]string{other: "yq 3.4.3", filepath.Join(home, ".local", "bin"): "yq (https://github.com/mikefarah/yq/) version v4.55.1"} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "yq"), []byte("#!/bin/sh\necho '"+says+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", other+":/usr/bin:/bin")
	all, _, err := tools.Known()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	install.Run(t.Context(), &out, map[string]tools.Install{"yq": all["yq"]}, install.Options{Home: home})
	if !strings.Contains(out.String(), filepath.Join(home, ".local", "bin", "yq")) || !strings.Contains(out.String(), other) {
		t.Fatalf("want the real one and the one in its way: %s", out.String())
	}
}
