package manager_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

func TestCLIVersionKeepsPrereleaseAndDropsStyling(t *testing.T) {
	t.Parallel()
	if got := manager.CLIVersion("2.0.0-beta.3"); got != "2.0.0-beta.3" {
		t.Errorf("prerelease = %q", got)
	}
	if got := manager.CLIVersion("Already up to date \x1b[1m(\x1b[0mv1.\x1b[1m1.0\x1b[0m\x1b[1m)\x1b[0m"); got != "1.1.0" {
		t.Errorf("styled = %q", got)
	}
}
