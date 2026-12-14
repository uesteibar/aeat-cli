package update

import (
	"strings"
	"testing"
)

func TestDefaultChannel(t *testing.T) {
	for in, want := range map[string]Channel{
		"v0.1.0-pre.12":            Pre,
		"v0.1.0-pre.11-3-gabc1234": Pre,
		"v0.1.0":                   Stable,
		"v0.1.0-dirty":             Stable,
		"dev":                      Stable,
	} {
		if got := DefaultChannel(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestParseChannel(t *testing.T) {
	for in, want := range map[string]Channel{"stable": Stable, "pre": Pre} {
		if got, ok := ParseChannel(in); !ok || got != want {
			t.Errorf("%s: %s %v", in, got, ok)
		}
	}
	if _, ok := ParseChannel("beta"); ok {
		t.Error("beta is no channel")
	}
}

var releases = []Release{
	{Tag: "v0.2.0-pre.1", Prerelease: true},
	{Tag: "v0.1.1"},
	{Tag: "v0.1.0"},
	{Tag: "v0.1.0-pre.12", Prerelease: true},
	{Tag: "not-a-version"},
}

func TestNewest(t *testing.T) {
	for _, c := range []struct {
		ch   Channel
		want string
	}{{Stable, "v0.1.1"}, {Pre, "v0.2.0-pre.1"}} {
		r, ok := Newest(releases, c.ch)
		if !ok || r.Tag != c.want {
			t.Errorf("%s: %q %v, want %s", c.ch, r.Tag, ok, c.want)
		}
	}
	if _, ok := Newest(nil, Stable); ok {
		t.Error("no release, no newest")
	}
}

func TestAvailable(t *testing.T) {
	sec := []Release{
		{Tag: "v0.1.2"},
		{Tag: "v0.1.1", Security: true},
		{Tag: "v0.1.0"},
	}
	for _, c := range []struct {
		name, installed string
		list            []Release
		ch              Channel
		want            *Notice
	}{
		{"newer stable", "v0.1.0", releases, Stable, &Notice{Available: "v0.1.1"}},
		{"stable skips pre-releases", "v0.1.1", releases, Stable, nil},
		{"pre includes them", "v0.1.1", releases, Pre, &Notice{Available: "v0.2.0-pre.1"}},
		{"up to date", "v0.2.0-pre.1", releases, Pre, nil},
		{"newer than every release", "v0.3.0", releases, Pre, nil},
		{"source build on the newest tag", "v0.1.1-3-gabc1234", releases, Stable, nil},
		{"source build on an older tag", "v0.1.0-3-gabc1234-dirty", releases, Stable, &Notice{Available: "v0.1.1"}},
		{"build without a tag", "dev", releases, Pre, nil},
		{"a newer security fix marks the notice", "v0.1.0", sec, Stable, &Notice{Available: "v0.1.2", Security: true}},
		{"a security fix already installed does not", "v0.1.1", sec, Stable, &Notice{Available: "v0.1.2"}},
	} {
		got := Available(c.installed, c.list, c.ch)
		switch {
		case got == nil && c.want == nil:
		case got == nil || c.want == nil || *got != *c.want:
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestParseReleases(t *testing.T) {
	body := `[
	 {"tag_name":"v0.2.0","prerelease":false,"draft":false,"body":"Fixes.\r\nSecurity: yes\n",
	  "assets":[{"id":7,"name":"aeat_linux_amd64","size":10,"browser_download_url":"https://github.com/o/r/releases/download/v0.2.0/aeat_linux_amd64"}]},
	 {"tag_name":"v0.2.1","draft":true,"body":""},
	 {"tag_name":"v0.1.0","prerelease":false,"body":"First."}
	]`
	got, err := ParseReleases(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("drafts do not count: %+v", got)
	}
	if !got[0].Security || got[1].Security {
		t.Errorf("security marks: %+v", got)
	}
	if a, ok := got[0].Asset("aeat_linux_amd64"); !ok || a.ID != 7 || !strings.HasPrefix(a.URL, "https://github.com/") {
		t.Errorf("asset: %+v %v", a, ok)
	}
	if _, err := ParseReleases(strings.NewReader("{")); err == nil {
		t.Error("broken JSON parses")
	}
}

func TestNotes(t *testing.T) {
	notes := "\x1b[31mRed\x1b[0m title\r\n\n" +
		"Line\x07 two\x1b]0;evil title\x07\n" +
		"Security: yes\n" +
		"\u202eright-to-left\n" +
		"five\nsix\nseven\n"
	got := NoteLines(notes, 5)
	want := []string{"Red title", "Line two", "Security: yes", "right-to-left", "five"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("notes: %q", got)
	}
	if NoteLines("", 5) != nil {
		t.Error("no notes, no lines")
	}
}

func TestSecurityMark(t *testing.T) {
	for notes, want := range map[string]bool{
		"Security: yes":           true,
		"Fixes.\n  security: YES": true,
		"Security: no":            false,
		"Not a Security: yes":     false,
		"":                        false,
	} {
		if got := securityMark(notes); got != want {
			t.Errorf("%q: %v", notes, got)
		}
	}
}
