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
