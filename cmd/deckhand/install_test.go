package main

import (
	"bytes"
	"testing"
)

func TestInstallBadFlagAndEmptyListExitUsage(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, errb bytes.Buffer
	if c := run(t.Context(), []string{"install", "--bogus"}, &out, &errb); c != 2 {
		t.Fatalf("bad flag = %d %s", c, errb.String())
	}
	out.Reset()
	errb.Reset()
	if c := run(t.Context(), []string{"install"}, &out, &errb); c != 2 {
		t.Fatalf("empty list = %d %s", c, errb.String())
	}
}

func TestInstallListAndUnknownNames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	var out, errb bytes.Buffer
	for _, args := range [][]string{{"install", "nosuch"}, {"install", "--set", "nosuch"}} {
		if c := run(t.Context(), args, &out, &errb); c != 2 {
			t.Fatalf("%v = %d %s", args, c, errb.String())
		}
	}
	out.Reset()
	if c := run(t.Context(), []string{"install", "--list", "--json"}, &out, &errb); c != 0 {
		t.Fatalf("list = %d %s", c, errb.String())
	}
	for _, want := range []string{`"name":"claude"`, `"name":"cursor-agent"`, `"name":"brew"`, `"source":"https://claude.ai/install.sh"`} {
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Errorf("list lacks %s: %s", want, out.String())
		}
	}
}
