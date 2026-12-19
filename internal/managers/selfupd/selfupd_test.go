package selfupd_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/managers/selfupd"
	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

func TestJudgeAndSelfUpdateSwitch(t *testing.T) {
	t.Parallel()
	r := selfupd.Judge(`{"current_version":"0.9.3","update_available":true,"message":"Update available: v0.9.3 → v1.1.0"}`, "0.9.3")
	if !r.Outdated || r.Target != "1.1.0" {
		t.Errorf("json = %+v", r)
	}
	if r := selfupd.Judge("latest is 1.2.0\n", "1.2.0"); r.Outdated {
		t.Errorf("equal = %+v", r)
	}
	if got := selfupd.SelfUpdateOn(&tools.SelfUpdate{File: "/nonexistent.json", Key: "k"}, "/"); got != "unknown" {
		t.Errorf("SelfUpdateOn = %s", got)
	}
}
