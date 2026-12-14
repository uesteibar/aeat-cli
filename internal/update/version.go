// Package update tells when a new release of aeat exists and checks a
// release before aeat installs it: the version order, the channels, the
// cache of the daily check, the release source and the SHA-256 of
// SHA256SUMS. It never installs anything; internal/setup does.
package update

import (
	"regexp"
	"strconv"
	"strings"
)

// Version is a release tag (v0.1.0-pre.12) or a build from source (git
// describe: v0.1.0-pre.11-3-gabc1234, or with -dirty).
type Version struct {
	major, minor, patch int
	pre                 []string
	dev                 bool
	raw                 string
}

// devSuffix is what git describe adds after the last tag: commits since
// the tag and the hash, and -dirty for local changes.
var devSuffix = regexp.MustCompile(`^(.+?)(-[0-9]+-g[0-9a-f]{4,40})?(-dirty)?$`)

var identifier = regexp.MustCompile(`^[0-9A-Za-z-]+$`)

// ParseVersion reads a tag or a git describe of a tag. A build without a
// tag (dev, a bare hash) is not a version.
func ParseVersion(s string) (Version, bool) {
	m := devSuffix.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	v, ok := parseSemver(m[1])
	if !ok {
		return Version{}, false
	}
	v.dev = m[2] != "" || m[3] != ""
	v.raw = s
	return v, true
}

func parseSemver(s string) (Version, bool) {
	s = strings.TrimPrefix(s, "v")
	s, _, _ = strings.Cut(s, "+") // build metadata does not count
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	var nums [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || (len(p) > 1 && p[0] == '0') {
			return Version{}, false
		}
		nums[i] = n
	}
	v := Version{major: nums[0], minor: nums[1], patch: nums[2]}
	if hasPre {
		for _, id := range strings.Split(pre, ".") {
			if !identifier.MatchString(id) {
				return Version{}, false
			}
			v.pre = append(v.pre, id)
		}
	}
	return v, true
}

// Prerelease reports whether the tag has a pre-release part.
func (v Version) Prerelease() bool { return len(v.pre) > 0 }

// Dev reports whether this is a build from source after or beside a tag.
func (v Version) Dev() bool { return v.dev }

// String is the version as it was read.
func (v Version) String() string { return v.raw }

// Base is the tag the version stands on.
func (v Version) Base() string {
	s := "v" + strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor) + "." + strconv.Itoa(v.patch)
	if len(v.pre) > 0 {
		s += "-" + strings.Join(v.pre, ".")
	}
	return s
}

// Compare orders by semantic versioning. A build from source comes after
// the tag it stands on and before the next release.
func (v Version) Compare(o Version) int {
	for _, d := range [3]int{v.major - o.major, v.minor - o.minor, v.patch - o.patch} {
		if d != 0 {
			return sign(d)
		}
	}
	if c := comparePre(v.pre, o.pre); c != 0 {
		return c
	}
	switch {
	case v.dev == o.dev:
		return 0
	case v.dev:
		return 1
	}
	return -1
}

// comparePre: no pre-release is newer than any pre-release; identifiers
// compare one by one, numbers as numbers and before words.
func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		na, aNum := number(a[i])
		nb, bNum := number(b[i])
		switch {
		case aNum && bNum:
			if na != nb {
				return sign(na - nb)
			}
		case aNum:
			return -1
		case bNum:
			return 1
		default:
			if c := strings.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
	}
	return sign(len(a) - len(b))
}

func number(s string) (int, bool) {
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
