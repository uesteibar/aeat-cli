package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// releases is a release source with a list and no files.
type releases struct {
	list []update.Release
}

func (r releases) Releases(context.Context) ([]update.Release, error) { return r.list, nil }

func (r releases) Download(context.Context, update.Asset, int64) ([]byte, error) {
	return nil, update.ErrNotFound
}

func (m *machine) withReleases(tags ...string) *machine {
	var list []update.Release
	for _, tag := range tags {
		list = append(list, update.Release{Tag: tag, Prerelease: strings.Contains(tag, "-")})
	}
	m.releases = releases{list: list}
	return m
}

func TestUpdateNeedsRootToChangeTheBinary(t *testing.T) {
	m := newMachine(t).withReleases("v0.2.0")
	m.euid = 1000
	m.version = "v0.1.0"
	for _, args := range [][]string{{"update"}, {"update", "--rollback"}, {"update", "--yes"}} {
		r := m.run(args...)
		wantExit(t, r, proto.ExitDenied)
		if !strings.Contains(r.err, "aeat update changes the system: run it with sudo.") {
			t.Fatalf("%v: %q", args, r.err)
		}
	}
}

func TestUpdateCheckNeedsNoRoot(t *testing.T) {
	m := newMachine(t).withReleases("v0.2.0", "v0.3.0-rc.1")
	m.euid = 1000
	m.version = "v0.1.0"
	r := m.run("update", "--check", "--json")
	wantExit(t, r, proto.ExitOK)
	var got struct {
		Result setup.SelfUpdated `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("%v: %s", err, r.out)
	}
	want := setup.SelfUpdated{From: "v0.1.0", To: "v0.2.0", Channel: update.Stable}
	if got.Result != want {
		t.Fatalf("result %+v, want %+v", got.Result, want)
	}
	if !strings.Contains(r.err, "A new version is out: v0.2.0") {
		t.Fatalf("stderr %q", r.err)
	}
}

func TestUpdateFlagsThatDoNotGoTogether(t *testing.T) {
	m := newMachine(t).withReleases("v0.2.0")
	m.version = "v0.1.0"
	for _, args := range [][]string{
		{"update", "--version"},                   // no tag
		{"update", "v0.2.0"},                      // a tag without --version
		{"update", "--channel", "nightly"},        // no such channel
		{"update", "--rollback", "--check"},       // a rollback is no check
		{"update", "--rollback", "--from", "/x"},  // nor an update from a folder
		{"update", "--check", "--from", "/x"},     // --from has no list to check
		{"update", "--version", "latest", "more"}, // one tag
	} {
		r := m.run(args...)
		wantExit(t, r, proto.ExitUsage)
	}
}

func TestConfigSetUpdateCheckWithoutBroker(t *testing.T) {
	m := newMachine(t)
	r := m.run("config", "set", setup.KeyUpdateCheck, setup.UpdateCheckOff)
	wantExit(t, r, proto.ExitOK)
	st, err := update.LoadSettings(filepath.Join(m.root, update.SettingsPath))
	if err != nil || st.Check == nil || *st.Check {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(m.root, setup.ConfigPath)); err == nil {
		t.Fatal("it made a broker configuration")
	}
}
