// Package registry is the single list of managers, in claim order: local clone first, then the
// language managers.
package registry

import (
	"slices"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/bun"
	"github.com/Rethunk-Tech/deckhand/internal/managers/cargo"
	"github.com/Rethunk-Tech/deckhand/internal/managers/clone"
	"github.com/Rethunk-Tech/deckhand/internal/managers/gomgr"
	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

// SkipOnlyHolds are the managers that cannot take a version ceiling.
var SkipOnlyHolds = []string{"clone", "flatpak", "appimage"}

// All returns every manager, detected or not.
func All() []manager.Manager {
	return []manager.Manager{clone.New(), gomgr.New(), cargo.New(), uv.New(), bun.New()}
}

// Split divides all into detected and skipped managers.
func Split(all []manager.Manager) (detected, skipped []manager.Manager) {
	for _, m := range all {
		if m.Detect() {
			detected = append(detected, m)
		} else {
			skipped = append(skipped, m)
		}
	}
	return detected, skipped
}

// Known reports whether id names a registered manager.
func Known(id string) bool {
	return slices.ContainsFunc(All(), func(m manager.Manager) bool { return m.ID() == id })
}
