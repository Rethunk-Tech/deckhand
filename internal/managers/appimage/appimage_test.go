package appimage_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/appimage"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func TestParseStripsCommitAndKeepsSpacedNames(t *testing.T) {
	t.Parallel()
	in := "Prism Launcher   [11.1.1]          [GithubUpdater|embedded]       /home/u/Apps/prism_launcher.appimage   \n" +
		"Mortar (fe26ed)   [Not specified]   [UpdatesNotAvailable]          /home/u/Apps/mortar.appimage   \n"
	up := "Prism Launcher   [Update available, GithubUpdater|embedded]       /home/u/Apps/prism_launcher.appimage   \n"
	pkgs := appimage.Parse(in, up)
	if len(pkgs) != 2 || pkgs[0].Name != "/home/u/Apps/prism_launcher.appimage" || pkgs[0].Note != "Prism Launcher" || pkgs[0].Meta["pending"] == "" {
		t.Fatalf("Parse = %+v", pkgs)
	}
	if m := pkgs[1]; m.Name != "/home/u/Apps/mortar.appimage" || m.Note != "Mortar: GearLever has no update source" || m.Version != "unknown" || m.Flags[0] != "untracked" {
		t.Errorf("mortar = %+v", m)
	}
}

func TestParseUnknownVersionStillOffersAPendingUpdate(t *testing.T) {
	t.Parallel()
	in := "Widget   [Not specified]   [GithubUpdater]   /home/u/Apps/widget.appimage   \n"
	up := "Widget   [Update available, GithubUpdater]   /home/u/Apps/widget.appimage   \n"
	p := appimage.Parse(in, up)[0]
	if p.Version != "unknown" || p.Meta["pending"] == "" {
		t.Fatalf("Parse = %+v", p)
	}
	rel, err := (&appimage.Manager{}).Latest(t.Context(), p, "")
	if err != nil || !rel.Outdated {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}

func TestRunningDetectsGearLeverRefusal(t *testing.T) {
	t.Parallel()
	if !appimage.Running("Prism Launcher is running, skipping update") || appimage.Running("Updated to 11.1.2") {
		t.Error("Running must match a skipped-because-running line only")
	}
}

func TestEmbeddedVersionAndLatest(t *testing.T) {
	t.Parallel()
	bin := []byte("\x00junk\ninfo:\n  productName: \"Mortar\" # app\n  productIdentifier: \"x\"\n  version: \"0.10.0\" # only place\n\x00")
	if v := appimage.EmbeddedVersion(bin, "Mortar"); v != "0.10.0" {
		t.Fatalf("EmbeddedVersion = %q", v)
	}
	if v := appimage.EmbeddedVersion(bin, "Other"); v != "" {
		t.Errorf("other product read %q", v)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.9.1"}`)
	}))
	defer srv.Close()
	defer appimage.SetAPIBase(srv.URL)()
	rel, err := (&appimage.Manager{}).Latest(t.Context(), manager.Pkg{Version: "0.10.0", Meta: map[string]string{"repo": "o/r"}}, "")
	if err != nil || !rel.Decided || rel.Outdated || rel.Overall != "0.9.1" {
		t.Errorf("Latest = %+v, %v", rel, err)
	}
}

func TestSelfUpdatingOnlyForConfiguredNames(t *testing.T) {
	t.Parallel()
	known := map[string]tools.AppImage{"Mortar": {Releases: "o/mortar"}}
	other := manager.Pkg{Note: "Other: x", Flags: []string{"untracked"}, Meta: map[string]string{}}
	if err := appimage.SelfUpdating(t.Context(), &other, known); err != nil || other.Flags[0] != "untracked" {
		t.Fatalf("unconfigured row changed: %+v, %v", other, err)
	}
	mortar := manager.Pkg{Note: "Mortar: x", Flags: []string{"untracked"}, Meta: map[string]string{"path": "/nonexistent.appimage"}}
	_ = appimage.SelfUpdating(t.Context(), &mortar, known)
	if mortar.Flags[0] != "self" || mortar.Meta["repo"] != "o/mortar" {
		t.Errorf("configured row not marked: %+v", mortar)
	}
}

func TestLatestCommandTracksAnAppImageGearLeverCannot(t *testing.T) {
	t.Parallel()
	p := appimage.Parse("Grok Bot   [1.13.1]   [UpdatesNotAvailable]   /home/u/Apps/grok_bot.appimage   \n", "")[0]
	known := map[string]tools.AppImage{"Grok Bot": {Latest: []string{"echo", "Grok_Bot_1.14.0.AppImage"}}}
	if err := appimage.SelfUpdating(t.Context(), &p, known); err != nil || p.Meta["info_latest"] == "" {
		t.Fatalf("SelfUpdating = %v, meta %+v", err, p.Meta)
	}
	rel, err := appimage.New().Latest(t.Context(), p, "")
	if err != nil || !rel.Outdated || rel.Overall != "1.14.0" {
		t.Fatalf("Latest = %+v, %v", rel, err)
	}
	p = appimage.Parse("Grok Bot   [2.0.0-beta.3]   [UpdatesNotAvailable]   /home/u/Apps/grok_bot.appimage   \n", "")[0]
	known = map[string]tools.AppImage{"Grok Bot": {Latest: []string{"echo", "2.0.0-beta.3"}}}
	if err := appimage.SelfUpdating(t.Context(), &p, known); err != nil {
		t.Fatal(err)
	}
	rel, err = appimage.New().Latest(t.Context(), p, "")
	if err != nil || rel.Outdated || rel.Overall != "2.0.0-beta.3" {
		t.Fatalf("prerelease Latest = %+v, %v", rel, err)
	}
}

func TestUpdateCommandMakesTheRowActionableAndGetsItsPath(t *testing.T) {
	t.Parallel()
	p := appimage.Parse("Grok Bot   [1.13.1]   [UpdatesNotAvailable]   /home/u/Apps/grok_bot.appimage   \n", "")[0]
	known := map[string]tools.AppImage{"Grok Bot": {Latest: []string{"echo", "1.14.0"}, Update: []string{"sh", "-c", `echo "$APPIMAGE"`}}}
	if err := appimage.SelfUpdating(t.Context(), &p, known); err != nil || len(p.Flags) != 0 || p.Meta["info_latest"] != "" {
		t.Fatalf("SelfUpdating = %v, flags %v meta %+v", err, p.Flags, p.Meta)
	}
	out, err := appimage.New().Update(t.Context(), p, "")
	if err != nil || out != "/home/u/Apps/grok_bot.appimage\n" {
		t.Fatalf("Update = %q, %v", out, err)
	}
}
