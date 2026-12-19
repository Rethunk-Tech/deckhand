package brew

import (
	"strconv"
	"strings"

	semverish "github.com/Rethunk-Tech/go-semverish"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
)

// splitRevision separates brew's packaging revision (`1.2.3_1`) from the upstream version.
func splitRevision(v string) (base string, rev int) {
	base, suffix, ok := strings.CutLast(v, "_")
	if !ok {
		return v, 0
	}
	n, err := strconv.Atoi(suffix)
	if err != nil || n < 0 {
		return v, 0
	}
	return base, n
}

// compare orders brew versions: upstream by semver, then by `_N` revision (absent is 0).
func compare(a, b string) (int, bool) {
	ab, ar := splitRevision(a)
	bb, br := splitRevision(b)
	c, ok := semverish.Compare(ab, bb)
	if !ok {
		return 0, false
	}
	if c == 0 {
		c = ar - br
	}
	switch {
	case c < 0:
		return -1, true
	case c > 0:
		return 1, true
	}
	return 0, true
}

// withinMax is manager.WithinMax with `_N` revisions ordered.
func withinMax(p manager.Pkg, latest string) bool {
	ceil := p.Meta["hold_max"]
	if ceil == "" {
		return true
	}
	c, ok := compare(latest, ceil)
	return !ok || c <= 0
}
