package clone

import "github.com/Rethunk-Tech/deckhand/internal/manager"

// UVTools exposes uvTools to the external test package.
func (m *Manager) UVTools() []manager.Pkg { return m.uvTools() }
