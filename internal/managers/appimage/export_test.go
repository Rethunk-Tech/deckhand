package appimage

import (
	"context"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

// SetAPIBase points Latest at a fixture server and returns the restore.
func SetAPIBase(u string) func() {
	old := apiBase
	apiBase = u
	return func() { apiBase = old }
}

// CheckEmbedded runs the embedded zsync check for p with a SHA-1 cache in cache.
func CheckEmbedded(ctx context.Context, cache string, p *manager.Pkg, info string) error {
	return (&Manager{cache: cache}).checkEmbedded(ctx, p, info)
}

// SetGitHubBase points the latest-download path at a fixture server and returns the restore.
func SetGitHubBase(u string) func() {
	old := ghBase
	ghBase = u
	return func() { ghBase = old }
}

// ListInstalled exposes the direct GearLever listing.
var ListInstalled = listInstalled
