// Package registry is the single list of managers, in claim order: local clone first, then the
// language managers, the system-package managers, the self-updaters before AppImages (a tools.toml
// entry is an explicit claim), and unowned last.
package registry

import (
	"slices"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/android"
	"github.com/Rethunk-Tech/deckhand/internal/managers/appimage"
	"github.com/Rethunk-Tech/deckhand/internal/managers/aur"
	"github.com/Rethunk-Tech/deckhand/internal/managers/brew"
	"github.com/Rethunk-Tech/deckhand/internal/managers/bun"
	"github.com/Rethunk-Tech/deckhand/internal/managers/bunrt"
	"github.com/Rethunk-Tech/deckhand/internal/managers/cargo"
	"github.com/Rethunk-Tech/deckhand/internal/managers/clone"
	"github.com/Rethunk-Tech/deckhand/internal/managers/dnf"
	"github.com/Rethunk-Tech/deckhand/internal/managers/dotnet"
	"github.com/Rethunk-Tech/deckhand/internal/managers/flatpak"
	"github.com/Rethunk-Tech/deckhand/internal/managers/gomgr"
	"github.com/Rethunk-Tech/deckhand/internal/managers/gotc"
	"github.com/Rethunk-Tech/deckhand/internal/managers/lpf"
	"github.com/Rethunk-Tech/deckhand/internal/managers/npm"
	"github.com/Rethunk-Tech/deckhand/internal/managers/rustup"
	"github.com/Rethunk-Tech/deckhand/internal/managers/selfupd"
	"github.com/Rethunk-Tech/deckhand/internal/managers/snap"
	"github.com/Rethunk-Tech/deckhand/internal/managers/unowned"
	"github.com/Rethunk-Tech/deckhand/internal/managers/uv"
)

// SkipOnlyHolds are the managers that cannot take a version ceiling.
var SkipOnlyHolds = []string{"clone", "flatpak", "appimage", "lpf"}

// system are the managers that install system-wide; flatpak's system installation only.
var system = []string{"flatpak", "snap", "dnf", "lpf", "aur"}

// System keeps the managers --system reports.
func System(all []manager.Manager) []manager.Manager {
	return slices.DeleteFunc(slices.Clone(all), func(m manager.Manager) bool { return !slices.Contains(system, m.ID()) })
}

// All returns every manager, detected or not.
func All() []manager.Manager {
	b := brew.New()
	a := android.New()
	return []manager.Manager{
		clone.New(), gomgr.New(), cargo.New(), rustup.New(), uv.New(), bun.New(), bunrt.New(), gotc.New(),
		b, flatpak.New(), snap.New(), dnf.New(), lpf.New(), aur.New(), dotnet.New(), npm.New(b.Prefixes), a, selfupd.New(), appimage.New(), unowned.New(a.Prefixes),
	}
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
