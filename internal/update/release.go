package update

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/uesteibar/aeat-cli/internal/style"
)

// Channel says which releases a machine follows.
type Channel string

const (
	// Stable ignores pre-releases.
	Stable Channel = "stable"
	// Pre follows pre-releases too.
	Pre Channel = "pre"
)

// ParseChannel reads stable or pre.
func ParseChannel(s string) (Channel, bool) {
	switch c := Channel(s); c {
	case Stable, Pre:
		return c, true
	}
	return "", false
}

// DefaultChannel is pre when the installed version is a pre-release, so a
// machine on a pre-release hears of the next one; stable otherwise.
func DefaultChannel(installed string) Channel {
	if v, ok := ParseVersion(installed); ok && v.Prerelease() {
		return Pre
	}
	return Stable
}

// Release is one published release, as the GitHub API lists it.
type Release struct {
	Tag        string  `json:"tag"`
	Prerelease bool    `json:"prerelease,omitempty"`
	Security   bool    `json:"security,omitempty"`
	Notes      string  `json:"-"`
	Assets     []Asset `json:"-"`
}

// Asset is a file of a release.
type Asset struct {
	ID   int64
	Name string
	Size int64
	URL  string
}

// Asset finds a file of the release by name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// apiRelease is the part of a GitHub release this package reads.
type apiRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Body       string `json:"body"`
	Assets     []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// ParseReleases reads the answer of GET /repos/{owner}/{repo}/releases.
// Drafts do not count.
func ParseReleases(r io.Reader) ([]Release, error) {
	var list []apiRelease
	if err := json.NewDecoder(r).Decode(&list); err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	var out []Release
	for _, a := range list {
		if a.Draft {
			continue
		}
		rel := Release{Tag: a.Tag, Prerelease: a.Prerelease, Security: securityMark(a.Body), Notes: a.Body}
		for _, f := range a.Assets {
			rel.Assets = append(rel.Assets, Asset{ID: f.ID, Name: f.Name, Size: f.Size, URL: f.URL})
		}
		out = append(out, rel)
	}
	return out, nil
}

// securityLine in the notes of a release marks it as a security fix.
const securityLine = "security: yes"

func securityMark(notes string) bool {
	for _, line := range strings.Split(notes, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), securityLine) {
			return true
		}
	}
	return false
}

// follows reports whether a machine on the channel takes the release.
func follows(ch Channel, r Release, v Version) bool {
	return ch == Pre || (!r.Prerelease && !v.Prerelease())
}

// Newest is the newest release of the channel.
func Newest(list []Release, ch Channel) (Release, bool) {
	var best Release
	var bestV Version
	found := false
	for _, r := range list {
		v, ok := ParseVersion(r.Tag)
		if !ok || v.Dev() || !follows(ch, r, v) {
			continue
		}
		if !found || v.Compare(bestV) > 0 {
			best, bestV, found = r, v, true
		}
	}
	return best, found
}

// Notice is what the CLI tells: a newer release, and whether a release
// newer than the installed one fixes a security problem.
type Notice struct {
	Available string `json:"available"`
	Security  bool   `json:"security"`
}

// Available compares the installed version with the releases of the
// channel. A build without a tag is never told to update, and a build from
// source only of a release newer than the tag it stands on.
func Available(installed string, list []Release, ch Channel) *Notice {
	cur, ok := ParseVersion(installed)
	if !ok {
		return nil
	}
	newest, ok := Newest(list, ch)
	if !ok {
		return nil
	}
	if nv, _ := ParseVersion(newest.Tag); nv.Compare(cur) <= 0 {
		return nil
	}
	n := &Notice{Available: newest.Tag}
	for _, r := range list {
		v, ok := ParseVersion(r.Tag)
		if ok && r.Security && follows(ch, r, v) && v.Compare(cur) > 0 {
			n.Security = true
		}
	}
	return n
}

// NoteLines are the first lines of release notes that have text, made
// safe for a terminal: no control character, no escape sequence, no
// character that reorders text.
func NoteLines(notes string, limit int) []string {
	var out []string
	for _, line := range strings.Split(style.Clean(notes), "\n") {
		line = strings.TrimSpace(strings.Map(printable, line))
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) == limit {
			break
		}
	}
	return out
}

func printable(r rune) rune {
	if r == '\n' {
		return r
	}
	if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar {
		return -1
	}
	return r
}
