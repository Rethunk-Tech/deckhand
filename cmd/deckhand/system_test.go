package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemFlag(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(v, filepath.Join(dir, v))
	}
	for name, body := range map[string]string{
		"dnf": `[ "$1" = check-update ] || exit 1
echo "bash.x86_64 9.0-1 updates"; echo "kernel.x86_64 7.0-1 updates"; exit 100`,
		"rpm":  `echo "bash.x86_64	8.0-1"; echo "kernel.x86_64	6.0-1"`,
		"sudo": `echo called >>"` + dir + `/sudo.log"`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	// The operator's SDK would make apply fetch the live Android repository.
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	var out, errb bytes.Buffer
	cli := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		errb.Reset()
		if c := run(t.Context(), args, &out, &errb); c != want {
			t.Errorf("%v = %d, want %d: %s%s", args, c, want, out.String(), errb.String())
		}
		return out.String()
	}
	has := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("missing %q in:\n%s", w, got)
			}
		}
	}
	has(cli(0, "--system", "--managers"), "detected dnf")
	has(cli(0, "--system"), "bash.x86_64", "deckhand apply --system")
	if got := cli(0, "apply", "--dry-run"); strings.Contains(got, "sudo") {
		t.Errorf("without --system:\n%s", got)
	}
	has(cli(1, "apply", "--system", "--dry-run"), "would run: sudo dnf upgrade\n")
	has(cli(1, "apply", "--system", "--dry-run", "bash"), "would run: sudo dnf upgrade bash.x86_64\n")
	cli(0, "hold", "dnf:kernel", "--skip")
	has(cli(1, "apply", "--system", "--dry-run"), "would run: sudo dnf upgrade --exclude=kernel --exclude=kernel.x86_64\n", "dnf:kernel.x86_64: held, left out")
	has(cli(1, "apply", "--system"), "FAIL dnf: no terminal on stdin, run: sudo dnf upgrade --exclude=kernel")
	if _, err := os.Stat(filepath.Join(dir, "sudo.log")); err == nil {
		t.Error("sudo ran without a terminal")
	}
}
