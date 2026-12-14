package cli_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// statusJSON is the result of aeat status --json.
type statusJSON struct {
	proto.StatusResult
	Update *update.Notice `json:"update"`
}

// checks records how the CLI asked for the update check.
type checks struct {
	mu      sync.Mutex
	network []bool
	res     update.Result
}

func (c *checks) check(_ context.Context, network bool) update.Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.network = append(c.network, network)
	return c.res
}

func (c *checks) asked() []bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.network
	c.network = nil
	return out
}

const newVersion = "v0.2.0"

var sprintf = fmt.Sprintf

func TestStatusTellsOfANewVersion(t *testing.T) {
	l := start(t, devinstance.Settings{})
	ch := &checks{res: update.Result{Notice: &update.Notice{Available: newVersion}}}
	c := callerOf(t, l.Dir.Client())
	c.update = ch.check

	r := c.run("status", "--lang", "en")
	wantExit(t, r, 0)
	want := "! " + sprintf(i18n.EN.T().UpdateAvailable, newVersion) + "  → sudo aeat update"
	if lineWith(r.out, newVersion) != want {
		t.Fatalf("status:\n%s", r.out)
	}
	if got := ch.asked(); len(got) != 1 || !got[0] {
		t.Fatalf("status may check the network: %v", got)
	}

	st := decodeResult[statusJSON](t, c.run("status", "--json").response(t))
	if st.Update == nil || st.Update.Available != newVersion || st.Update.Security {
		t.Fatalf("JSON: %+v", st.Update)
	}

	ch.res = update.Result{}
	r = c.run("status", "--json")
	if !strings.Contains(r.out, `"update":null`) {
		t.Fatalf("no update is null:\n%s", r.out)
	}
	if strings.Contains(c.run("status").out, "sudo aeat update") {
		t.Fatal("status tells of an update that does not exist")
	}
}

func TestSecurityUpdateOnStandardError(t *testing.T) {
	l := start(t, devinstance.Settings{})
	ch := &checks{res: update.Result{Notice: &update.Notice{Available: newVersion, Security: true}}}
	c := callerOf(t, l.Dir.Client())
	c.update = ch.check

	r := c.run("policy", "--json", "--lang", "en")
	wantExit(t, r, 0)
	r.response(t) // stdout stays one JSON response
	if !strings.Contains(r.err, sprintf(i18n.EN.T().UpdateSecurity, newVersion)) || !strings.Contains(r.err, "sudo aeat update") {
		t.Fatalf("stderr:\n%s", r.err)
	}
	if got := ch.asked(); len(got) != 1 || got[0] {
		t.Fatalf("other commands read the cache only: %v", got)
	}

	ch.res.Notice.Security = false
	if r := c.run("policy"); r.err != "" {
		t.Fatalf("a plain update is told by status and doctor only:\n%s", r.err)
	}
}

func TestStatusShowsTheSecurityLineOnce(t *testing.T) {
	l := start(t, devinstance.Settings{})
	ch := &checks{res: update.Result{Notice: &update.Notice{Available: newVersion, Security: true}}}
	c := callerOf(t, l.Dir.Client())
	c.update = ch.check
	r := c.run("status", "--lang", "en")
	if strings.Count(r.out+r.err, newVersion) != 1 || !strings.Contains(r.out, sprintf(i18n.EN.T().UpdateSecurity, newVersion)) {
		t.Fatalf("stdout:\n%s\nstderr:\n%s", r.out, r.err)
	}
}

func TestDoctorTellsOfANewVersion(t *testing.T) {
	m := newMachine(t)
	m.euid = 1000
	ch := &checks{res: update.Result{Notice: &update.Notice{Available: newVersion}}}
	m.update = ch.check
	r := m.run("doctor")
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "! "+sprintf(i18n.EN.T().UpdateAvailable, newVersion)+"  → sudo aeat update") {
		t.Fatalf("doctor:\n%s", r.out)
	}
	if got := ch.asked(); len(got) != 1 || !got[0] {
		t.Fatalf("doctor may check the network: %v", got)
	}
	type doctorJSON struct {
		doctorResult
		Update *update.Notice `json:"update"`
	}
	got := decodeResult[doctorJSON](t, m.run("doctor", "--json").response(t))
	if got.Update == nil || got.Update.Available != newVersion {
		t.Fatalf("JSON: %+v", got.Update)
	}

	ch.res = update.Result{Dev: true}
	if r := m.run("doctor"); !strings.Contains(r.out, sprintf(i18n.EN.T().UpdateDev, testVer)) {
		t.Fatalf("a build from source:\n%s", r.out)
	}
}
