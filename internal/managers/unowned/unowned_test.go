package unowned_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/unowned"
)

func TestScanSkipsClaimedLeftoversAndFencedTrees(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	tree := filepath.Join(home, "tree")
	for _, d := range []string{bin, tree} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"bin/tool", "bin/claimed", "bin/tool.bak", "tree/inner"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(tree, "inner"), filepath.Join(bin, "linked")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	claimed := map[string]bool{filepath.Join(bin, "claimed"): true}
	got := unowned.New(nil).Scan(claimed, manager.Fence{All: []string{tree}})
	if len(got) != 1 || got[0].Name != "tool" {
		t.Fatalf("Scan = %+v", got)
	}
	if got := unowned.New(nil).Scan(claimed, manager.Fence{Failed: []string{bin}}); len(got) != 0 {
		t.Errorf("a failed manager's tree must be fenced: %+v", got)
	}
}

func TestScanSkipsScriptsAndOwnedInstallTrees(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "bin")
	inst := filepath.Join(home, ".local", "share", "cursor-agent", "v1")
	for _, d := range []string{bin, inst} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for f, body := range map[string]string{"bin/wrapper": "#!/bin/sh\n", "bin/real": "\x7fELF", ".local/share/cursor-agent/v1/agent": "\x7fELF"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(inst, "agent"), filepath.Join(bin, "agent")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	got := unowned.New(nil).Scan(nil, manager.Fence{})
	if len(got) != 1 || got[0].Name != "real" {
		t.Fatalf("Scan = %+v", got)
	}
}

func TestScanSkipsAndroidSDKRoot(t *testing.T) {
	home := t.TempDir()
	sdk := filepath.Join(home, "elsewhere", "Sdk")
	bin := filepath.Join(sdk, "platform-tools")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "adb"), []byte("\x7fELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	if got := unowned.New(func() []string { return []string{sdk} }).Scan(nil, manager.Fence{}); len(got) != 0 {
		t.Fatalf("adb under ANDROID_HOME must not be unowned: %+v", got)
	}
}
