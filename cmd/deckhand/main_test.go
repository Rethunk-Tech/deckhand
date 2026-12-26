package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/report"
)

func TestHoldVerbAndExitCodes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, errb bytes.Buffer
	run := func(args ...string) int {
		out.Reset()
		errb.Reset()
		return run(t.Context(), args, &out, &errb)
	}
	if c := run("hold", "uv:ruff", "0.17.8", "--reason", "x"); c != 0 {
		t.Fatalf("hold = %d %s", c, errb.String())
	}
	for _, v := range []string{"0.17.x", "^0.17", "latest"} {
		if c := run("hold", "uv:ruff", v); c != 2 {
			t.Errorf("unorderable %s exits %d", v, c)
		}
	}
	if c := run("hold", "brew:jq", "1.8.1_2"); c != 0 {
		t.Errorf("a brew revision is a version: %d %s", c, errb.String())
	}
	if c := run("hold", "clone:canon", "1.0.0"); c != 2 {
		t.Errorf("a version hold on clone exits 2, got %d", c)
	}
	if c := run("hold", "clone:canon", "--skip"); c != 0 {
		t.Errorf("skip hold on clone = %d %s", c, errb.String())
	}
	if c := run("hold", "no-such-tool-anywhere", "--skip", "--until", "2001-01-01"); c != 0 || !strings.Contains(errb.String(), "matches no current row") {
		t.Errorf("unmatched hold = %d %q", c, errb.String())
	}
	if c := run("hold"); c != 0 || !strings.Contains(out.String(), "uv:ruff 0.17.8: x\n") ||
		!strings.Contains(out.String(), "no-such-tool-anywhere --skip until 2001-01-01 (expired)\n") {
		t.Errorf("list = %d %q", c, out.String())
	}
	if c := run("hold", "--rm", "uv:ruff"); c != 0 {
		t.Errorf("rm = %d %s", c, errb.String())
	}
	if c := run("hold", "--rm", "uv:ruff"); c != 2 {
		t.Errorf("removing a missing hold exits 2, got %d", c)
	}
	if c := run("apply", "--bogus"); c != 2 {
		t.Errorf("apply with an unknown flag exits %d", c)
	}
	if c := run("--bogus"); c != 2 {
		t.Errorf("unknown flag exits %d", c)
	}
	if c := run("no-such-tool-anywhere"); c != 2 {
		t.Errorf("unknown tool exits %d: %s", c, errb.String())
	}
	if testing.Short() {
		return
	}
	c := run("--json")
	if c != 0 && c != 1 {
		t.Fatalf("report exits %d: %s", c, errb.String())
	}
	var rep map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"actionable", "major", "info", "current", "managers", "degraded"} {
		if _, ok := rep[k]; !ok {
			t.Errorf("JSON lacks %q", k)
		}
	}
}

func TestVersionFlag(t *testing.T) {
	var out strings.Builder
	if c := run(t.Context(), []string{"--version"}, &out, io.Discard); c != 0 || !strings.HasPrefix(out.String(), "deckhand ") {
		t.Errorf("--version: code %d, out %q", c, out.String())
	}
}

func TestHoldRejectsShortFlags(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if code := run(t.Context(), []string{"hold", "-x", "--skip"}, io.Discard, io.Discard); code != exitUsage {
		t.Errorf("short flag exit = %d, want %d", code, exitUsage)
	}
}

// Help must return before the apply lock, a network lookup or a write: the homes it could touch stay empty.
func TestHelpPrintsUsageAndDoesNoWork(t *testing.T) {
	home, cfg, cache := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("PATH", t.TempDir())
	check := func(args []string, prefix string) {
		t.Helper()
		var out, errb strings.Builder
		if c := run(t.Context(), args, &out, &errb); c != 0 || !strings.HasPrefix(out.String(), prefix) || errb.Len() != 0 {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, c, out.String(), errb.String())
		}
	}
	for _, a := range []string{"--help", "-h", "help"} {
		check([]string{a}, "usage: deckhand ")
	}
	for _, args := range [][]string{{"hold", "--help"}, {"hold", "uv:ruff", "1.0", "-h"}, {"apply", "--help"}, {"apply", "--major", "-h"}, {"install", "--help"}, {"install", "-h"}} {
		check(args, "usage: deckhand "+args[0])
	}
	for _, d := range []string{home, cfg, cache} {
		if entries, _ := os.ReadDir(d); len(entries) != 0 {
			t.Errorf("help wrote to %s: %v", d, entries)
		}
	}
}

func TestSkipOnlyInFindsAVersionHoldRefusal(t *testing.T) {
	t.Parallel()
	rep := report.Report{Current: []report.Row{{Manager: "uv"}}, Info: []report.Row{{Manager: "clone"}}}
	if got := skipOnlyIn(rep); got != "clone" {
		t.Errorf("skipOnlyIn = %q", got)
	}
	if err := refuseUnqualifiedSkipOnly(rep); err == nil || !strings.Contains(err.Error(), "clone takes --skip holds only") {
		t.Errorf("unqualified clone refusal = %v", err)
	}
	if got := skipOnlyIn(report.Report{Current: []report.Row{{Manager: "uv"}}}); got != "" {
		t.Errorf("uv takes versions, got %q", got)
	}
}
