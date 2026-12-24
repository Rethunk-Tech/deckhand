package manager

import (
	"strconv"
	"strings"
)

// CompareDotted orders dotted numeric versions of any length (NuGet allows four parts).
func CompareDotted(a, b string) (int, bool) {
	x, ok1 := DottedNumbers(a)
	y, ok2 := DottedNumbers(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			if p < q {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// DottedNumbers splits a dotted numeric version into its parts.
func DottedNumbers(v string) ([]int, bool) {
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}
