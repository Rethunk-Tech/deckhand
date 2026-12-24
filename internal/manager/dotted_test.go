package manager_test

import (
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

func TestCompareDottedOrdersFourPartVersions(t *testing.T) {
	t.Parallel()
	if c, ok := manager.CompareDotted("11.1.0.9782", "11.3.0.10298"); !ok || c >= 0 {
		t.Errorf("CompareDotted = %d, %v", c, ok)
	}
	if c, ok := manager.CompareDotted("1.0", "1.0.0"); !ok || c != 0 {
		t.Errorf("unequal length zeros = %d, %v", c, ok)
	}
	if _, ok := manager.CompareDotted("2.0.0-preview.1", "2.0.0"); ok {
		t.Error("a prerelease must not be dotted-numeric")
	}
}
