package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeList struct {
	calls int
	list  []Release
	err   error
}

func (f *fakeList) releases(context.Context) ([]Release, error) {
	f.calls++
	return f.list, f.err
}

func checker(t *testing.T, installed string, src *fakeList, now *time.Time, env map[string]string) Checker {
	t.Helper()
	home := t.TempDir()
	if env == nil {
		env = map[string]string{}
	}
	if _, ok := env["HOME"]; !ok {
		env["HOME"] = home
	}
	return Checker{
		Installed: installed,
		Getenv:    func(k string) string { return env[k] },
		Now:       func() time.Time { return *now },
		Settings:  func() Settings { return Settings{} },
		List:      src.releases,
	}
}

func TestCheckOnceADay(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	c := checker(t, "v0.1.0", src, &now, nil)

	got := c.Check(context.Background(), true)
	if got.Notice == nil || got.Notice.Available != "v0.2.0" || src.calls != 1 {
		t.Fatalf("first check: %+v, %d calls", got, src.calls)
	}
	now = now.Add(23 * time.Hour)
	if got := c.Check(context.Background(), true); got.Notice == nil || src.calls != 1 {
		t.Fatalf("within a day the cache answers: %+v, %d calls", got, src.calls)
	}
	now = now.Add(time.Hour)
	c.Check(context.Background(), true)
	if src.calls != 2 {
		t.Fatalf("a day later it checks again: %d calls", src.calls)
	}
}

func TestOnlyStatusAndDoctorCheck(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	c := checker(t, "v0.1.0", src, &now, nil)
	if got := c.Check(context.Background(), false); got.Notice != nil || src.calls != 0 {
		t.Fatalf("without network: %+v, %d calls", got, src.calls)
	}
	c.Check(context.Background(), true)
	if got := c.Check(context.Background(), false); got.Notice == nil || src.calls != 1 {
		t.Fatalf("other commands read the cache: %+v", got)
	}
}

func TestFailedCheckWaitsADay(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	c := checker(t, "v0.1.0", src, &now, nil)
	c.Check(context.Background(), true)

	now = now.Add(25 * time.Hour)
	src.err = errors.New("offline")
	got := c.Check(context.Background(), true)
	if got.Notice == nil || got.Notice.Available != "v0.2.0" {
		t.Fatalf("a failed check keeps what the cache knew: %+v", got)
	}
	now = now.Add(time.Hour)
	c.Check(context.Background(), true)
	if src.calls != 2 {
		t.Fatalf("a failed check waits a day too: %d calls", src.calls)
	}
}

func TestCheckOff(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	off := false
	for name, c := range map[string]Checker{
		"user":    checker(t, "v0.1.0", &fakeList{}, &now, map[string]string{EnvNoCheck: "1"}),
		"machine": checker(t, "v0.1.0", &fakeList{}, &now, nil),
	} {
		if name == "machine" {
			c.Settings = func() Settings { return Settings{Check: &off} }
		}
		src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
		c.List = src.releases
		if got := c.Check(context.Background(), true); got.Notice != nil || !got.Off || src.calls != 0 {
			t.Errorf("%s: %+v, %d calls", name, got, src.calls)
		}
	}
}

func TestDevBuildNeverChecks(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	got := checker(t, "dev", src, &now, nil).Check(context.Background(), true)
	if got.Notice != nil || !got.Dev || src.calls != 0 {
		t.Fatalf("%+v, %d calls", got, src.calls)
	}
	got = checker(t, "v0.2.0-1-gabc1234", src, &now, nil).Check(context.Background(), true)
	if got.Notice != nil || !got.Dev {
		t.Fatalf("source build: %+v", got)
	}
}

func TestMachineChannel(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0-pre.1", Prerelease: true}, {Tag: "v0.1.1"}}}
	c := checker(t, "v0.1.1", src, &now, nil)
	if got := c.Check(context.Background(), true); got.Notice != nil {
		t.Fatalf("stable by default on a release: %+v", got)
	}
	c.Settings = func() Settings { return Settings{Channel: Pre} }
	if got := c.Check(context.Background(), false); got.Notice == nil || got.Notice.Available != "v0.2.0-pre.1" {
		t.Fatalf("pre channel: %+v", got)
	}
}

func TestCacheFile(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	xdg := t.TempDir()
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	c := checker(t, "v0.1.0", src, &now, map[string]string{"XDG_CACHE_HOME": xdg})
	c.Check(context.Background(), true)
	fi, err := os.Stat(filepath.Join(xdg, "aeat", "update.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}

	home := t.TempDir()
	path, ok := CachePath(func(k string) string { return map[string]string{"HOME": home, "XDG_CACHE_HOME": "relative"}[k] })
	if !ok || path != filepath.Join(home, ".cache", "aeat", "update.json") {
		t.Fatalf("fallback: %s %v", path, ok)
	}
	if _, ok := CachePath(func(string) string { return "" }); ok {
		t.Fatal("no home, no cache")
	}
}

func TestNoHomeNoCheck(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	src := &fakeList{list: []Release{{Tag: "v0.2.0"}}}
	c := checker(t, "v0.1.0", src, &now, map[string]string{"HOME": ""})
	if got := c.Check(context.Background(), true); got.Notice != nil || src.calls != 0 {
		t.Fatalf("without a cache it would check each time: %+v %d", got, src.calls)
	}
}

func TestSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aeat", "update.json")
	if s, err := LoadSettings(path); err != nil || s.Check != nil || s.Channel != "" {
		t.Fatalf("missing file: %+v %v", s, err)
	}
	off := false
	if err := SaveSettings(path, Settings{Check: &off, Channel: Pre}); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil || s.Check == nil || *s.Check || s.Channel != Pre {
		t.Fatalf("%+v %v", s, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("every user reads it: %v", fi.Mode().Perm())
	}
}
