package brew_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/brew"
)

func TestBuildKeepsOnRequestAndOutdatedDependencies(t *testing.T) {
	t.Parallel()
	info := `{"formulae":[
	 {"name":"act","tap":"homebrew/core","installed":[{"version":"0.2.99","installed_on_request":true}]},
	 {"name":"python@3.15","tap":"homebrew/core","installed":[{"version":"3.15.3","installed_on_request":false}]},
	 {"name":"abseil","tap":"homebrew/core","installed":[{"version":"1","installed_on_request":false}]}]}`
	out := `{"formulae":[{"name":"python@3.15","current_version":"3.15.4"}],"casks":[]}`
	pkgs, err := brew.New().Build([]byte(info), []byte(out))
	if err != nil || len(pkgs) != 2 || pkgs[1].Meta["current"] != "3.15.4" {
		t.Fatalf("Build = %+v, %v", pkgs, err)
	}
	if v := brew.TapVersion("class X\n  version \"3.8.0-beta.11\"\n  url \"x/v9/\"\n"); v != "3.8.0-beta.11" {
		t.Errorf("TapVersion = %q", v)
	}
}
