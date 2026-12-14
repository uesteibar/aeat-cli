package update

import "testing"

func TestVersionOrder(t *testing.T) {
	// Each version is older than the next one.
	ordered := []string{
		"v0.0.9",
		"v0.1.0-pre.2",
		"v0.1.0-pre.11",
		"v0.1.0-pre.11-4-gabc1234-dirty",
		"v0.1.0-pre.12",
		"v0.1.0-rc.1",
		"v0.1.0",
		"v0.1.1",
		"v0.2.0-pre.1",
		"v0.2.0",
		"v1.0.0",
	}
	for i := 0; i+1 < len(ordered); i++ {
		a, ok := ParseVersion(ordered[i])
		if !ok {
			t.Fatalf("%s does not parse", ordered[i])
		}
		b, ok := ParseVersion(ordered[i+1])
		if !ok {
			t.Fatalf("%s does not parse", ordered[i+1])
		}
		if a.Compare(b) >= 0 || b.Compare(a) <= 0 {
			t.Errorf("%s should be older than %s", ordered[i], ordered[i+1])
		}
	}
}

func TestVersionEqual(t *testing.T) {
	a, _ := ParseVersion("v0.1.0-pre.12")
	b, _ := ParseVersion("0.1.0-pre.12")
	if a.Compare(b) != 0 {
		t.Fatal("a leading v does not change the version")
	}
}

func TestVersionKinds(t *testing.T) {
	for _, c := range []struct {
		in        string
		ok        bool
		pre, dev  bool
		base      string
		wantedRaw string
	}{
		{in: "v0.1.0", ok: true, base: "v0.1.0"},
		{in: "v0.1.0-pre.12", ok: true, pre: true, base: "v0.1.0-pre.12"},
		{in: "v0.1.0-pre.11-3-gabc1234", ok: true, pre: true, dev: true, base: "v0.1.0-pre.11"},
		{in: "v0.1.0-dirty", ok: true, dev: true, base: "v0.1.0"},
		{in: "v0.1.0-2-g0123abc", ok: true, dev: true, base: "v0.1.0"},
		{in: "dev", ok: false},
		{in: "b650e3b", ok: false},
		{in: "b650e3b-dirty", ok: false},
		{in: "", ok: false},
		{in: "v1.2", ok: false},
		{in: "v1.2.3-", ok: false},
		{in: "v1.2.3-pre..1", ok: false},
	} {
		v, ok := ParseVersion(c.in)
		if ok != c.ok {
			t.Errorf("%q: parsed %v, want %v", c.in, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if v.Prerelease() != c.pre || v.Dev() != c.dev || v.Base() != c.base {
			t.Errorf("%q: pre %v dev %v base %q; want %v %v %q", c.in, v.Prerelease(), v.Dev(), v.Base(), c.pre, c.dev, c.base)
		}
	}
}
