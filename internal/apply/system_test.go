package apply_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/aur"
	"github.com/Rethunk-Tech/deckhand/internal/managers/snap"
	"github.com/Rethunk-Tech/deckhand/internal/report"
)

type sysFake struct {
	manager.Manager
	ver map[string]string
}

func (f *sysFake) InstalledVersion(_ context.Context, n string) (string, error) { return f.ver[n], nil }

func (f *sysFake) Installed(context.Context) ([]manager.Pkg, error) {
	return []manager.Pkg{{Name: "system/app", Version: f.ver["system/app"]}}, nil
}

func (f *sysFake) Update(context.Context, manager.Pkg, string) (string, error) {
	return "", errors.New("not allowed")
}

func TestRunSystem(t *testing.T) {
	dnf := &sysFake{ver: map[string]string{"a": "1", "b": "1"}}
	byID := map[string]manager.Manager{"dnf": dnf}
	txns := []apply.Txn{{ID: "dnf", Argv: []string{"sudo", "dnf", "upgrade"}, Rows: []report.Row{
		{Key: "dnf:a", Tool: "a", Installed: "1"}, {Key: "dnf:b", Tool: "b", Installed: "1"},
	}}}
	var w bytes.Buffer
	calls := 0
	h := apply.Host{Terminal: func() bool { return true }, Exec: func(context.Context, []string) error {
		calls++
		dnf.ver["a"] = "2"
		return nil
	}}
	failed, ran, _ := apply.RunSystem(t.Context(), &w, byID, txns, h)
	if failed != 1 || !ran || calls != 1 || !strings.Contains(w.String(), "ok   dnf:a 1 -> 2") || !strings.Contains(w.String(), "FAIL dnf:b: not applied") {
		t.Errorf("failed %d ran %v calls %d:\n%s", failed, ran, calls, w.String())
	}

	// A refused system flatpak is retried once, in one sudo command.
	fp := &sysFake{ver: map[string]string{"system/app": "old"}}
	var argv []string
	h.Exec = func(_ context.Context, a []string) error {
		argv, fp.ver["system/app"] = a, "new"
		return nil
	}
	w.Reset()
	items := []apply.Item{{Row: report.Row{Key: "flatpak:system/app", Tool: "system/app", Installed: "old"}, Target: "new"}}
	if n := apply.RunSystemFlatpaks(t.Context(), &w, fp, items, h); n != 0 || !slices.Contains(argv, "sudo") {
		t.Errorf("flatpak failed %d, argv %v:\n%s", n, argv, w.String())
	}
}

func TestAURAndSnapCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	a := aur.New()
	if _, err := a.Transaction(nil, nil, true); err == nil {
		t.Error("no helper must fail")
	}
	for _, h := range []string{"yay", "paru"} { // paru wins once both exist
		if err := os.WriteFile(filepath.Join(dir, h), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := a.Transaction([]string{"x"}, []string{"y", "z"}, false)
		if want := []string{h, "-S", "--aur", "--ignore=y,z", "x"}; os.Geteuid() != 0 && (err != nil || !slices.Equal(got, want)) {
			t.Errorf("named = %v %v, want %v", got, err, want)
		}
		if got, _ := a.Transaction([]string{"x"}, nil, true); os.Geteuid() != 0 && !slices.Equal(got, []string{h, "-Sua"}) {
			t.Errorf("all = %v", got)
		}
	}
	s := snap.New()
	if got, _ := s.Transaction([]string{"x"}, nil, true); !slices.Equal(got, []string{"sudo", "snap", "refresh"}) {
		t.Errorf("snap all = %v", got)
	}
	if got, _ := s.Transaction([]string{"x"}, []string{"y"}, true); !slices.Equal(got, []string{"sudo", "snap", "refresh", "x"}) {
		t.Errorf("snap with a hold = %v", got)
	}
}
