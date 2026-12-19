package uv

import (
	"regexp"
	"strconv"
	"strings"
)

// version is a PEP 440 version reduced to what ordering needs.
type version struct {
	release []int
	preRank int // 0 none, else a=1 b=2 rc=3.
	preNum  int
	post    int // -1 none.
	dev     int // -1 none.
	hasPre  bool
}

var pepRE = regexp.MustCompile(`(?i)^v?(\d+(?:\.\d+)*)` +
	`(?:[-_.]?(alpha|a|beta|b|preview|pre|c|rc)[-_.]?(\d*))?` +
	`(?:-(\d+)|[-_.]?(?:post|rev|r)[-_.]?(\d*))?` +
	`(?:[-_.]?dev[-_.]?(\d*))?(?:\+[a-z0-9.]+)?$`)

func parse(s string) (version, bool) {
	m := pepRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return version{}, false
	}
	v := version{post: -1, dev: -1}
	for part := range strings.SplitSeq(m[1], ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return version{}, false
		}
		v.release = append(v.release, n)
	}
	if m[2] != "" {
		v.hasPre = true
		switch strings.ToLower(m[2]) {
		case "a", "alpha":
			v.preRank = 1
		case "b", "beta":
			v.preRank = 2
		default:
			v.preRank = 3
		}
		v.preNum, _ = strconv.Atoi(m[3])
	}
	switch {
	case m[4] != "":
		v.post, _ = strconv.Atoi(m[4])
	case strings.Contains(strings.ToLower(s), "post") || strings.Contains(strings.ToLower(s), "rev"):
		v.post, _ = strconv.Atoi(m[5])
	}
	if strings.Contains(strings.ToLower(s), "dev") {
		v.dev, _ = strconv.Atoi(m[6])
	}
	return v, true
}

func (v version) prerelease() bool { return v.hasPre || v.dev >= 0 }

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// compare orders two PEP 440 versions.
func compare(a, b version) int {
	n := max(len(a.release), len(b.release))
	for i := range n {
		if c := cmpInt(at(a.release, i), at(b.release, i)); c != 0 {
			return c
		}
	}
	if c := cmpInt(preKey(a), preKey(b)); c != 0 {
		return c
	}
	if c := cmpInt(a.preNum, b.preNum); c != 0 {
		return c
	}
	if c := cmpInt(a.post, b.post); c != 0 {
		return c
	}
	return cmpInt(devKey(a), devKey(b))
}

func at(r []int, i int) int {
	if i < len(r) {
		return r[i]
	}
	return 0
}

// preKey puts a bare dev release before every prerelease and a final release after them.
func preKey(v version) int {
	switch {
	case !v.hasPre && v.post < 0 && v.dev >= 0:
		return -1
	case !v.hasPre:
		return 4
	}
	return v.preRank
}

func devKey(v version) int {
	if v.dev < 0 {
		return int(^uint(0) >> 1)
	}
	return v.dev
}

// nextMajor is the first release that crosses cur's major: the first non-zero component bumped.
func nextMajor(v version) string {
	rel := append([]int(nil), v.release...)
	for len(rel) < 3 {
		rel = append(rel, 0)
	}
	i := 0
	for i < len(rel)-1 && rel[i] == 0 {
		i++
	}
	rel[i]++
	parts := make([]string, i+1)
	for j := 0; j <= i; j++ {
		parts[j] = strconv.Itoa(rel[j])
	}
	return strings.Join(parts, ".")
}
