package bun_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/bun"
)

func TestParseSplitsGitDependencyAtFirstAt(t *testing.T) {
	git := bun.New().Parse("└── cli@git+ssh://git@github.com/org/cli.git\n")
	if len(git) != 1 || git[0].Name != "cli" || git[0].Version != "git+ssh://git@github.com/org/cli.git" {
		t.Fatalf("git spec = %+v", git)
	}
}
