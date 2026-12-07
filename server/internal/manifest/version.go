package manifest

import (
	"strconv"
	"strings"
)

// Version is a dotted version with up to three numbers; missing parts are zero.
type Version struct {
	Major, Minor, Patch int
}

func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
}

// AtLeast reports whether v >= min.
func (v Version) AtLeast(minimum Version) bool {
	if v.Major != minimum.Major {
		return v.Major > minimum.Major
	}
	if v.Minor != minimum.Minor {
		return v.Minor > minimum.Minor
	}
	return v.Patch >= minimum.Patch
}

// parseMinimum reads ">=X", ">=X.Y" or ">=X.Y.Z".
func parseMinimum(s string) (Version, bool) {
	rest, ok := strings.CutPrefix(s, ">=")
	if !ok {
		return Version{}, false
	}
	return parseDotted(rest)
}

func parseDotted(s string) (Version, bool) {
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return Version{}, false
	}
	var n [3]int
	for i, p := range parts {
		if p == "" || len(p) > 6 {
			return Version{}, false
		}
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || strings.HasPrefix(p, "+") {
			return Version{}, false
		}
		n[i] = v
	}
	return Version{Major: n[0], Minor: n[1], Patch: n[2]}, true
}

// FindVersion extracts the first dotted version (at least X.Y) from tool output such as
// "git version 2.47.0.windows.1", "go version go1.27.4 windows/amd64", "v22.12.0" or "10.28.0".
func FindVersion(out string) (Version, bool) {
	for i := 0; i < len(out); i++ {
		if out[i] < '0' || out[i] > '9' || (i > 0 && isDigitOrDot(out[i-1])) {
			continue
		}
		j := i
		dots := 0
		for j < len(out) && isDigitOrDot(out[j]) {
			if out[j] == '.' {
				dots++
			}
			j++
		}
		if dots == 0 {
			continue
		}
		candidate := strings.Trim(out[i:j], ".")
		parts := strings.Split(candidate, ".")
		if len(parts) > 3 {
			parts = parts[:3]
		}
		if v, ok := parseDotted(strings.Join(parts, ".")); ok {
			return v, true
		}
	}
	return Version{}, false
}

func isDigitOrDot(b byte) bool { return b == '.' || (b >= '0' && b <= '9') }
