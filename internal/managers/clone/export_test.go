package clone

import "github.com/Rethunk-Tech/deckhand/internal/manager"

// UVTools exposes uvTools to the external test package.
func (m *Manager) UVTools() []manager.Pkg { return m.uvTools() }

// UVInstallArgs exposes uvInstallArgs to the external test package.
func UVInstallArgs(p manager.Pkg, dir, branch string) []string { return uvInstallArgs(p, dir, branch) }

// Service exposes service to the external test package.
func (m *Manager) Service(dir string, p manager.Pkg) string { return m.service(dir, p) }

// GroupByClone exposes groupByClone to the external test package.
func GroupByClone(p []manager.Pkg) []manager.Pkg { return groupByClone(p) }
