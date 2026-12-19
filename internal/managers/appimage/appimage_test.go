package appimage_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/appimage"
)

func TestParseStripsCommitAndKeepsSpacedNames(t *testing.T) {
	t.Parallel()
	in := "Prism Launcher   [11.1.1]          [GithubUpdater|embedded]       /home/u/Apps/prism_launcher.appimage   \n" +
		"Mortar (fe26ed)   [Not specified]   [UpdatesNotAvailable]          /home/u/Apps/mortar.appimage   \n"
	up := "Prism Launcher   [Update available, GithubUpdater|embedded]       /home/u/Apps/prism_launcher.appimage   \n"
	pkgs := appimage.Parse(in, up)
	if len(pkgs) != 2 || pkgs[0].Name != "Prism Launcher" || pkgs[0].Meta["pending"] == "" {
		t.Fatalf("Parse = %+v", pkgs)
	}
	if m := pkgs[1]; m.Name != "Mortar" || m.Version != "" || m.Flags[0] != "untracked" {
		t.Errorf("mortar = %+v", m)
	}
}

func TestRunningDetectsGearLeverRefusal(t *testing.T) {
	t.Parallel()
	if !appimage.Running("Prism Launcher is running, skipping update") || appimage.Running("Updated to 11.1.2") {
		t.Error("Running must match a skipped-because-running line only")
	}
}
