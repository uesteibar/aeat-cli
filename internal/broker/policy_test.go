package broker

import (
	"errors"
	"net"
	"os"
	"os/user"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/proto"
)

// waitAudit waits for an audit line whose result is result.
func (h *harness) waitAudit(result string) map[string]any {
	h.t.Helper()
	return h.waitLine(0, "result", result)
}

// waitLine waits for an audit line, after the first skip lines, whose field
// is value.
func (h *harness) waitLine(skip int, field, value string) map[string]any {
	h.t.Helper()
	deadline := time.After(safetyNet)
	for {
		more := h.audit.next()
		for _, e := range h.auditEntries()[skip:] {
			if e[field] == value {
				return e
			}
		}
		select {
		case <-more:
		case <-deadline:
			h.t.Fatalf("no audit line with %s %s in %q", field, value, h.audit.String())
		}
	}
}

func TestAConnectionThatFailsBeforeARequestLeavesAnAuditLine(t *testing.T) {
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{}, caller)
	h := start(t, s)

	conn := holdConn(t, nw.addr, "127.0.0.4")
	conn.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
	e := h.waitAudit(auditHandshakeFailed)
	if e["listener"] != string(kindNetwork) || !strings.HasPrefix(e["remote"].(string), "127.0.0.4:") || e["holder"] != "•••••001R" {
		t.Fatalf("audit: %v", e)
	}
	if _, ok := e["verb"]; ok {
		t.Fatalf("a connection without a request has a verb: %v", e)
	}

	// A local connection whose peer the kernel cannot name.
	server, client := net.Pipe()
	defer client.Close()
	h.broker.handle(server, kindLocal)
	if e := h.waitAudit(auditPeerUnknown); e["listener"] != string(kindLocal) {
		t.Fatalf("audit: %v", e)
	}
}

// brokenWriter fails every write, as a full disk does.
type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestAuditWriteErrorsReachStandardErrorOncePerMinute(t *testing.T) {
	clock := &testClock{}
	h := start(t, setup{clock: clock, audit: brokenWriter{}})
	reports := func() []string {
		var out []string
		for _, line := range strings.Split(h.log.String(), "\n") {
			if strings.Contains(line, "audit log") {
				out = append(out, line)
			}
		}
		return out
	}

	for range 3 {
		decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	}
	if got := reports(); len(got) != 1 || !strings.Contains(got[0], "1 line") || !strings.Contains(got[0], "no space left on device") {
		t.Fatalf("after 3 lost lines in the first minute, standard error has %q", got)
	}
	clock.advance(time.Minute)
	decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	if got := reports(); len(got) != 2 || !strings.Contains(got[1], "3 lines") {
		t.Fatalf("a minute later, standard error has %q", got)
	}
}

func TestARefusedCallerReachesNothing(t *testing.T) {
	h := start(t, setup{comparecer: "on", local: `local = ["other"]`})
	for _, verb := range []string{proto.VerbList, proto.VerbDownload, proto.VerbComparecer, proto.VerbStatus, proto.VerbPolicy} {
		e := wantError(t, h.call(verb, proto.ItemArgs{ID: idAccessed}), proto.CodeNotCaller)
		if e.Caller == "" {
			t.Fatalf("%s: no caller in %+v", verb, e)
		}
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
	entries := h.auditEntries()
	if len(entries) != 5 {
		t.Fatalf("%d audit entries", len(entries))
	}
	entry := entries[1]
	uid := strconv.Itoa(os.Getuid())
	if entry["verb"] != proto.VerbDownload || entry["result"] != proto.CodeNotCaller || entry["id"] != idAccessed ||
		strconv.FormatFloat(entry["uid"].(float64), 'f', -1, 64) != uid || entry["process"] == "" {
		t.Fatalf("audit: %v", entry)
	}
	if u, err := user.LookupId(uid); err == nil && entry["caller"] != u.Username {
		t.Fatalf("audit caller %v, want %s", entry["caller"], u.Username)
	}
}

func TestLocalAllAcceptsEveryUser(t *testing.T) {
	h := start(t, setup{local: `local_all = true`})
	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	if st.Caller == "" {
		t.Fatal("no caller name")
	}
}

func TestAuditLog(t *testing.T) {
	h := start(t, setup{comparecer: "on"})
	decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
	decode[proto.DocumentResult](t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idAccessed}))
	decode[proto.DocumentResult](t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idPendingInPeriod}))
	wantError(t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idPendingPast}), proto.CodeNotOpened)

	entries := h.auditEntries()
	if len(entries) != 4 {
		t.Fatalf("%d audit entries: %s", len(entries), h.audit.String())
	}
	want := []struct{ verb, id, result, state string }{
		{proto.VerbList, "", "ok", ""},
		{proto.VerbDownload, idAccessed, "ok", proto.StateAccessed},
		{proto.VerbComparecer, idPendingInPeriod, "ok", proto.StatePending},
		{proto.VerbDownload, idPendingPast, proto.CodeNotOpened, proto.StateRejected},
	}
	for i, w := range want {
		e := entries[i]
		if e["verb"] != w.verb || e["result"] != w.result || e["holder"] != "•••••001R" || e["caller"] != userMe || e["time"] == "" {
			t.Errorf("entry %d: %v", i, e)
		}
		if id, _ := e["id"].(string); id != w.id {
			t.Errorf("entry %d id: %v", i, e)
		}
		if st, _ := e["state"].(string); st != w.state {
			t.Errorf("entry %d state: %v", i, e)
		}
	}
	if entries[2]["aeat_code"] != "00" {
		t.Errorf("comparecer AEAT code: %v", entries[2])
	}
	log := h.audit.String()
	for _, secret := range []string{"00000001R", "%PDF", "PRIVATE KEY", "APELLIDO"} {
		if strings.Contains(log, secret) {
			t.Errorf("the audit log holds %q", secret)
		}
	}
}

func TestRateLimitPerCaller(t *testing.T) {
	h := start(t, setup{rate: 3})
	for range 3 {
		decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	}
	e := wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeRateLimited)
	if e.RetryAfterSeconds < 1 || e.Detail != "requests" {
		t.Fatalf("rate_limited: %+v", e)
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
	if entry := h.lastAudit(); entry["result"] != proto.CodeRateLimited || entry["verb"] != proto.VerbList {
		t.Fatalf("audit: %v", entry)
	}
}

func TestReload(t *testing.T) {
	h := start(t, setup{comparecer: "off"})
	h.editConfig(`comparecer = "off"`, `comparecer = "on"`)
	if err := h.broker.Reload(); err != nil {
		t.Fatal(err)
	}
	if p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil)); p.Comparecer != "on" {
		t.Fatalf("after reload: %+v", p)
	}

	// The identity stays: the file is no longer needed.
	if err := os.Remove(h.dir + "/identity.pem"); err != nil {
		t.Fatal(err)
	}
	h.editConfig(`local = ["me"]`, `local = ["other"]`)
	if err := h.broker.Reload(); err != nil {
		t.Fatal(err)
	}
	wantError(t, h.call(proto.VerbStatus, nil), proto.CodeNotCaller)
	h.editConfig(`local = ["other"]`, `local = ["me"]`)
	if err := h.broker.Reload(); err != nil {
		t.Fatal(err)
	}
	decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
}

func TestReloadKeepsTheOldConfigurationOnError(t *testing.T) {
	h := start(t, setup{comparecer: "off"})
	cases := []struct{ name, old, new string }{
		{"invalid value", `comparecer = "off"`, `comparecer = "maybe"`},
		{"unknown user", `local = ["me"]`, `local = ["nobody"]`},
		{"dev section needs a restart", `aeat_timeout = "5s"`, `aeat_timeout = "6s"`},
		{"listen section needs a restart", `b.sock"`, `c.sock"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, err := os.ReadFile(h.config)
			if err != nil {
				t.Fatal(err)
			}
			defer h.writeConfig(string(before))
			h.editConfig(c.old, c.new)
			if !strings.Contains(c.old, "comparecer") {
				h.editConfig(`comparecer = "off"`, `comparecer = "on"`)
			}
			if err := h.broker.Reload(); err == nil {
				t.Fatal("reload accepted the change")
			}
			if p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil)); p.Comparecer != "off" {
				t.Fatalf("the old configuration is gone: %+v", p)
			}
			if !strings.Contains(h.log.String(), "keeping the old configuration") {
				t.Fatalf("log: %s", h.log.String())
			}
		})
	}
}

func TestAdminSocket(t *testing.T) {
	h := start(t, setup{comparecer: "off"})
	info, err := os.Stat(h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("admin socket mode %v", info.Mode().Perm())
	}

	h.editConfig(`comparecer = "off"`, `comparecer = "on"`)
	if res := decode[proto.ReloadResult](t, h.callAdmin(proto.VerbAdminReload, nil)); !res.Reloaded {
		t.Fatal("not reloaded")
	}
	if p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil)); p.Comparecer != "on" {
		t.Fatalf("after admin reload: %+v", p)
	}
	h.editConfig(`comparecer = "on"`, `comparecer = "maybe"`)
	wantError(t, h.callAdmin(proto.VerbAdminReload, nil), proto.CodeInvalidArgument)

	wantError(t, h.callAdmin(proto.VerbList, proto.ListArgs{}), proto.CodeInvalidArgument)

	h.broker.adminUID++ // the tests do not run as the broker user any more
	wantError(t, h.callAdmin(proto.VerbAdminReload, nil), proto.CodeNotAdmin)
	if entry := h.lastAudit(); entry["verb"] != proto.VerbAdminReload || entry["result"] != proto.CodeNotAdmin {
		t.Fatalf("audit: %v", entry)
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}
