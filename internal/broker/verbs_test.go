package broker

import (
	"bytes"
	"crypto/tls"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Items of the default scenario of the fake, holder 00000001R, at its
// clock of 2026-12-01.
const (
	idPendingInPeriod = "0000000000001" // notification, made available 2026-11-29
	idPendingPast     = "0000000000002" // notification, made available 2026-11-16
	idAccessed        = "0000000000003" // notification, accessed
	idCommunication   = "0000000000004" // communication, not opened
	idAnnulled        = "0000000000005" // communication, annulled
	idOtherHolder     = "0000000000006" // notification of 00000002W
	idUnknown         = "0000000000099"
)

const pdfMagic = "%PDF-"

func itemsByID(items []proto.Item) map[string]proto.Item {
	m := map[string]proto.Item{}
	for _, it := range items {
		m[it.ID] = it
	}
	return m
}

func TestListShowsTheThreeStates(t *testing.T) {
	h := start(t, setup{})
	res := decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
	if res.From != "2026-09-02" || res.To != "2026-12-01" {
		t.Fatalf("range %s..%s", res.From, res.To)
	}
	got := itemsByID(res.Items)
	if len(got) != 5 {
		t.Fatalf("items: %v", res.Items)
	}
	if _, ok := got[idOtherHolder]; ok {
		t.Fatal("the list shows an item of another holder")
	}
	pending := got[idPendingInPeriod]
	if pending.Type != proto.KindNotification || pending.State != proto.StatePending ||
		pending.Deadline == nil || *pending.Deadline != (proto.Deadline{LastDay: "2026-12-09", DaysLeft: 8}) {
		t.Fatalf("pending inside its period: %+v %+v", pending, pending.Deadline)
	}
	if pending.Holder != "•••••001R" || pending.MadeAvailable != "2026-11-29T09:00:00+01:00" || pending.Subject == "" || pending.Role != "T" {
		t.Fatalf("public data: %+v", pending)
	}
	past := got[idPendingPast]
	if past.State != proto.StateRejected || past.Deadline == nil || *past.Deadline != (proto.Deadline{LastDay: "2026-11-26", DaysLeft: -5}) {
		t.Fatalf("pending after its period: %+v %+v", past, past.Deadline)
	}
	if a := got[idAccessed]; a.State != proto.StateAccessed || a.Deadline != nil {
		t.Fatalf("accessed: %+v", a)
	}
	if c := got[idCommunication]; c.Type != proto.KindCommunication || c.State != proto.StatePending || c.Deadline != nil {
		t.Fatalf("communication: %+v", c)
	}
	if h.accesoCalls() != 0 {
		t.Fatal("list called Acceso")
	}
}

func TestListFilters(t *testing.T) {
	h := start(t, setup{})
	ids := func(args proto.ListArgs) []string {
		res := decode[proto.ListResult](t, h.call(proto.VerbList, args))
		var out []string
		for _, it := range res.Items {
			out = append(out, it.ID)
		}
		slices.Sort(out)
		return out
	}
	cases := []struct {
		args proto.ListArgs
		want []string
	}{
		{proto.ListArgs{Pending: true}, []string{idPendingInPeriod, idPendingPast, idCommunication, idAnnulled}},
		{proto.ListArgs{Type: proto.TypeNotifications}, []string{idPendingInPeriod, idPendingPast, idAccessed}},
		{proto.ListArgs{Type: proto.TypeCommunications, Pending: true}, []string{idCommunication, idAnnulled}},
		{proto.ListArgs{From: "2026-11-20"}, []string{idPendingInPeriod, idCommunication}},
		{proto.ListArgs{To: "2026-11-01"}, []string{idAccessed, idAnnulled}},
	}
	for _, c := range cases {
		slices.Sort(c.want)
		if got := ids(c.args); !slices.Equal(got, c.want) {
			t.Errorf("%+v: got %v, want %v", c.args, got, c.want)
		}
	}
}

func TestListRangeRules(t *testing.T) {
	h := start(t, setup{})
	cases := []struct {
		args     proto.ListArgs
		from, to string
	}{
		{proto.ListArgs{From: "2026-10-15"}, "2026-10-15", "2026-12-01"},
		{proto.ListArgs{From: "2026-06-01"}, "2026-06-01", "2026-08-30"},
		{proto.ListArgs{To: "2026-11-30"}, "2026-09-01", "2026-11-30"},
		{proto.ListArgs{From: "2026-03-01", To: "2026-05-30"}, "2026-03-01", "2026-05-30"},
		{proto.ListArgs{From: "2026-11-30", To: "2026-11-30"}, "2026-11-30", "2026-11-30"},
	}
	for _, c := range cases {
		res := decode[proto.ListResult](t, h.call(proto.VerbList, c.args))
		if res.From != c.from || res.To != c.to {
			t.Errorf("%+v: range %s..%s, want %s..%s", c.args, res.From, res.To, c.from, c.to)
		}
	}
}

// The default window, and the window of show, reach exactly 90 days back
// from the broker's today: the most the AEAT accepts.
func TestTheWindowReachesNinetyDaysBack(t *testing.T) {
	const (
		id90 = "0000000000090"
		id91 = "0000000000091"
	)
	sc := fakeaeat.Default()
	madrid := func(s string) time.Time {
		d, err := time.ParseInLocation(time.DateTime, s, soap.Madrid)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	sc.Items = append(sc.Items,
		fakeaeat.Item{ID: id90, Type: "N", NIF: "00000001R", Subject: "Requerimiento de prueba", MadeAvailable: madrid("2026-09-02 09:00:00"), State: "P"},
		fakeaeat.Item{ID: id91, Type: "N", NIF: "00000001R", Subject: "Requerimiento de prueba", MadeAvailable: madrid("2026-09-01 09:00:00"), State: "P"},
	)
	h := start(t, setup{scenario: sc})

	got := itemsByID(decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{})).Items)
	if _, ok := got[id90]; !ok {
		t.Error("list leaves out the item of 90 days ago")
	}
	if _, ok := got[id91]; ok {
		t.Error("list shows the item of 91 days ago")
	}
	if it := decode[proto.Item](t, h.call(proto.VerbShow, proto.ItemArgs{ID: id90})); it.ID != id90 {
		t.Errorf("show %s: %+v", id90, it)
	}
	e := wantError(t, h.call(proto.VerbShow, proto.ItemArgs{ID: id91}), proto.CodeNotFound)
	if !strings.Contains(e.Message, "90 days") {
		t.Errorf("not_found says %q", e.Message)
	}
}

func TestARangeOverNinetyDaysSaysWhy(t *testing.T) {
	h := start(t, setup{})
	e := wantError(t, h.call(proto.VerbList, proto.ListArgs{From: "2026-03-01", To: "2026-05-31"}), proto.CodeInvalidArgument)
	for _, want := range []string{"2026-03-01", "2026-05-31", "91 days", "90"} {
		if !strings.Contains(e.Message, want) {
			t.Errorf("message %q does not say %q", e.Message, want)
		}
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

// The CLI says these in the language of the person: the detail tells them
// apart.
func TestADateErrorSaysWhichItIs(t *testing.T) {
	h := start(t, setup{})
	for _, tc := range []struct {
		args   proto.ListArgs
		detail string
	}{
		{proto.ListArgs{To: "2026-12-02"}, proto.DetailFutureDate},
		{proto.ListArgs{From: "2026-12-02"}, proto.DetailFutureDate},
		{proto.ListArgs{From: "2026-11-02", To: "2026-11-01"}, proto.DetailDatesReversed},
		{proto.ListArgs{From: "2026-03-01", To: "2026-05-31"}, proto.DetailRangeTooLong},
	} {
		if e := wantError(t, h.call(proto.VerbList, tc.args), proto.CodeInvalidArgument); e.Detail != tc.detail {
			t.Errorf("%+v: detail %q, want %q", tc.args, e.Detail, tc.detail)
		}
	}
}

func TestInvalidArgumentsNeverReachTheAEAT(t *testing.T) {
	h := start(t, setup{comparecer: "on"})
	cases := []struct {
		name string
		raw  string
	}{
		{"unknown type", `{"v":1,"verb":"notifications.list","args":{"type":"x"}}`},
		{"bad date", `{"v":1,"verb":"notifications.list","args":{"from":"01-11-2026"}}`},
		{"range over 90 days", `{"v":1,"verb":"notifications.list","args":{"from":"2026-03-01","to":"2026-05-31"}}`},
		{"to before from", `{"v":1,"verb":"notifications.list","args":{"from":"2026-11-02","to":"2026-11-01"}}`},
		{"to after today", `{"v":1,"verb":"notifications.list","args":{"to":"2026-12-02"}}`},
		{"from after today", `{"v":1,"verb":"notifications.list","args":{"from":"2026-12-02"}}`},
		{"unknown argument", `{"v":1,"verb":"notifications.list","args":{"pending":true,"nif":"00000002W"}}`},
		{"wrong type", `{"v":1,"verb":"notifications.list","args":{"pending":"yes"}}`},
		{"short id", `{"v":1,"verb":"notifications.show","args":{"id":"123"}}`},
		{"id with letters", `{"v":1,"verb":"notifications.download","args":{"id":"000000000000A"}}`},
		{"no id", `{"v":1,"verb":"notifications.comparecer","args":{}}`},
		{"arguments for status", `{"v":1,"verb":"status","args":{"verbose":true}}`},
		{"unknown verb", `{"v":1,"verb":"notifications.delete","args":{"id":"0000000000001"}}`},
		{"admin verb on the caller socket", `{"v":1,"verb":"admin.reload"}`},
		{"enroll on the Unix socket", `{"v":1,"verb":"enroll.request","args":{"host":"h","user":"u"}}`},
		{"reveal on the Unix socket", `{"v":1,"verb":"enroll.reveal","args":{"nonce":"00"}}`},
		{"unknown top-level field", `{"v":1,"verb":"status","as":"root"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := roundTrip(t, dialUnix(t, h.socket), []byte(c.raw))
			wantError(t, r, proto.CodeInvalidArgument)
		})
	}
	r := roundTrip(t, dialUnix(t, h.socket), []byte(`{"v":2,"verb":"status"}`))
	wantError(t, r, proto.CodeUnsupportedVersion)
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

func TestShow(t *testing.T) {
	h := start(t, setup{})
	it := decode[proto.Item](t, h.call(proto.VerbShow, proto.ItemArgs{ID: idPendingPast}))
	if it.ID != idPendingPast || it.State != proto.StateRejected {
		t.Fatalf("show: %+v", it)
	}
	e := wantError(t, h.call(proto.VerbShow, proto.ItemArgs{ID: idUnknown}), proto.CodeNotFound)
	if e.ID != idUnknown {
		t.Fatalf("error id: %+v", e)
	}
	wantError(t, h.call(proto.VerbShow, proto.ItemArgs{ID: idOtherHolder}), proto.CodeNotFound)
	if h.accesoCalls() != 0 {
		t.Fatal("show called Acceso")
	}
}

func TestDownloadOfOpenedItems(t *testing.T) {
	h := start(t, setup{})
	for _, id := range []string{idCommunication, idAccessed} {
		res := decode[proto.DocumentResult](t, h.call(proto.VerbDownload, proto.ItemArgs{ID: id}))
		if res.Item.ID != id || res.Item.State != proto.StateAccessed || !bytes.HasPrefix(res.Document, []byte(pdfMagic)) || res.Metadata == nil {
			t.Fatalf("download %s: item %+v, %d bytes", id, res.Item, len(res.Document))
		}
		if res.Metadata.Holder != "•••••001R" {
			t.Fatalf("metadata holder %q", res.Metadata.Holder)
		}
	}
	if got, want := h.operations(), []string{"consulta", "acceso " + idCommunication, "consulta", "acceso " + idAccessed}; !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if it, _ := h.fake.Item(idCommunication); it.State != fakeaeat.StateAccessed {
		t.Fatal("the communication is not accessed after the download")
	}
}

func TestDownloadRefusesWhatIsNotOpened(t *testing.T) {
	for _, comparecer := range []string{"off", "on"} {
		t.Run("comparecer "+comparecer, func(t *testing.T) {
			h := start(t, setup{comparecer: comparecer})
			for _, id := range []string{idPendingInPeriod, idPendingPast} {
				e := wantError(t, h.call(proto.VerbDownload, proto.ItemArgs{ID: id}), proto.CodeNotOpened)
				if e.ID != id || e.Comparecer != comparecer || !strings.Contains(e.Message, "aeat notifications comparecer "+id) {
					t.Fatalf("error: %+v", e)
				}
				if it, _ := h.fake.Item(id); it.State != fakeaeat.StatePending {
					t.Fatalf("%s changed state", id)
				}
			}
			wantError(t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idUnknown}), proto.CodeNotFound)
			if n := h.accesoCalls(); n != 0 {
				t.Fatalf("%d Acceso calls: %v", n, h.operations())
			}
		})
	}
}

func TestComparecerOffMakesNoCall(t *testing.T) {
	h := start(t, setup{comparecer: "off"})
	for _, id := range []string{idPendingInPeriod, idUnknown} {
		e := wantError(t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: id}), proto.CodeComparecerOff)
		if e.ID != id {
			t.Fatalf("error: %+v", e)
		}
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
	entry := h.lastAudit()
	if entry["verb"] != proto.VerbComparecer || entry["result"] != proto.CodeComparecerOff || entry["id"] != idUnknown {
		t.Fatalf("audit: %v", entry)
	}
}

func TestComparecerOn(t *testing.T) {
	h := start(t, setup{comparecer: "on"})
	res := decode[proto.DocumentResult](t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idPendingInPeriod}))
	if !bytes.HasPrefix(res.Document, []byte(pdfMagic)) || !bytes.HasPrefix(res.Certificate, []byte(pdfMagic)) {
		t.Fatalf("documents: %d and %d bytes", len(res.Document), len(res.Certificate))
	}
	if res.Item.State != proto.StateAccessed || res.Item.Deadline != nil || res.Metadata == nil || res.Metadata.Accessed == "" {
		t.Fatalf("result: %+v %+v", res.Item, res.Metadata)
	}
	if it, _ := h.fake.Item(idPendingInPeriod); it.State != fakeaeat.StateAccessed {
		t.Fatal("the notification is not accessed")
	}
	if got, want := h.operations(), []string{"consulta", "acceso " + idPendingInPeriod}; !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}

	h.fake.ClearCalls()
	e := wantError(t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idPendingInPeriod}), proto.CodeAlreadyOpened)
	if e.ID != idPendingInPeriod || e.AEATCode != "" {
		t.Fatalf("second comparecer: %+v", e)
	}
	wantError(t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idCommunication}), proto.CodeNotNotification)
	wantError(t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idUnknown}), proto.CodeNotFound)
	if n := h.accesoCalls(); n != 0 {
		t.Fatalf("refusals called Acceso: %v", h.operations())
	}

	// The list said pending, the AEAT says 03: already opened elsewhere.
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceAcceso, Kind: fakeaeat.FaultCode, Code: "03", Count: 1}); err != nil {
		t.Fatal(err)
	}
	e = wantError(t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idPendingPast}), proto.CodeAlreadyOpened)
	if e.AEATCode != "03" {
		t.Fatalf("AEAT 03: %+v", e)
	}
	entry := h.lastAudit()
	if entry["result"] != proto.CodeAlreadyOpened || entry["aeat_code"] != "03" {
		t.Fatalf("audit: %v", entry)
	}
}

// consultaCalls counts the Consulta calls in the call log of the fake.
func (h *harness) consultaCalls() int {
	n := 0
	for _, c := range h.fake.Calls() {
		if c.Operation == soap.ServiceConsulta {
			n++
		}
	}
	return n
}

// ask sends a request on conn, as a CLI does, and does not wait for the
// answer.
func (h *harness) ask(conn net.Conn, verb string, args any) {
	h.t.Helper()
	if _, err := conn.Write(request(h.t, verb, args)); err != nil {
		h.t.Fatal(err)
	}
	conn.(interface{ CloseWrite() error }).CloseWrite()
}

// heldTimeout is the timeout of the AEAT calls of a test that holds them:
// the call must not end by itself while the test waits.
const heldTimeout = "1h"

// A caller that goes away ends its verb: the broker asks the AEAT for no
// further Consulta page. On TCP the broker learns it at its second probe.
func TestACallerThatGoesAwayStopsTheConsulta(t *testing.T) {
	sc := fakeaeat.Default()
	sc.PageSize = 1
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{scenario: sc, timeout: heldTimeout}, caller)
	h := start(t, s)
	decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
	if n := h.consultaCalls(); n < 3 {
		t.Fatalf("a whole list made %d Consulta calls, want one per item", n)
	}

	for name, dial := range map[string]func() net.Conn{
		"local": func() net.Conn { return dialUnix(t, h.socket) },
		"network": func() net.Conn {
			conn, _ := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{caller}})
			return conn
		},
	} {
		t.Run(name, func(t *testing.T) {
			h.fake.ClearCalls()
			page := h.hold(soap.ServiceConsulta)
			defer page.Release() // the next subtest holds with its own gate
			before := len(h.auditEntries())
			conn := dial()
			h.ask(conn, proto.VerbList, proto.ListArgs{})
			await(t, page.Arrived(), "the first page to reach the AEAT")
			conn.Close()
			await(t, page.Abandoned(), "the broker to give up the page")
			line := h.waitLine(before, "verb", proto.VerbList)
			if n := h.consultaCalls(); n != 1 || line["result"] != auditCallerGone {
				t.Fatalf("%d Consulta calls after the caller left, audit %v", n, line)
			}
		})
	}
}

// An open that reached the AEAT is not cut short: its legal effect is
// known and in the audit log. A caller that left before it gets no open.
func TestACallerThatGoesAwayDoesNotCutAnOpen(t *testing.T) {
	h := start(t, setup{comparecer: "on", timeout: heldTimeout})
	open := h.hold(soap.ServiceAcceso)
	conn := dialUnix(t, h.socket)
	h.ask(conn, proto.VerbComparecer, proto.ItemArgs{ID: idPendingInPeriod})
	await(t, open.Arrived(), "the open to reach the AEAT")
	conn.Close()
	await(t, h.gone, "the broker to find the caller gone")
	open.Release()
	line := h.waitLine(0, "verb", proto.VerbComparecer)
	if it, _ := h.fake.Item(idPendingInPeriod); it.State != fakeaeat.StateAccessed || line["result"] != auditResultOK || line["aeat_code"] != "00" {
		t.Fatalf("item %+v, audit %v", it, line)
	}

	h.fake.ClearCalls()
	find := h.hold(soap.ServiceConsulta)
	before := len(h.auditEntries())
	conn = dialUnix(t, h.socket)
	h.ask(conn, proto.VerbComparecer, proto.ItemArgs{ID: idPendingPast})
	await(t, find.Arrived(), "the search to reach the AEAT")
	conn.Close()
	await(t, find.Abandoned(), "the broker to give up the search")
	line = h.waitLine(before, "verb", proto.VerbComparecer)
	if n := h.accesoCalls(); n != 0 || line["result"] != auditCallerGone {
		t.Fatalf("%d Acceso calls after the caller left, audit %v", n, line)
	}
}

func TestAEATErrors(t *testing.T) {
	h := start(t, setup{comparecer: "on"})
	fault := func(f fakeaeat.Fault) {
		t.Helper()
		h.fake.ClearFaults()
		if err := h.fake.SetFault(f); err != nil {
			t.Fatal(err)
		}
	}
	fault(fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultCode, Code: "07"})
	e := wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeAEATError)
	if e.AEATCode != "07" || e.Detail != "consulta_range_too_long" || e.AEATMessage == "" {
		t.Fatalf("07: %+v", e)
	}
	fault(fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultCode, Code: "08"})
	if e := wantError(t, h.call(proto.VerbShow, proto.ItemArgs{ID: idAccessed}), proto.CodeAEATError); e.AEATCode != "08" {
		t.Fatalf("08: %+v", e)
	}
	// A short timeout only where the AEAT never answers: the other cases
	// must not depend on how fast an answer comes.
	mute := start(t, setup{timeout: "300ms"})
	if err := mute.fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultNoAnswer}); err != nil {
		t.Fatal(err)
	}
	if e := wantError(t, mute.call(proto.VerbList, proto.ListArgs{}), proto.CodeAEATUnreachable); e.Detail != "timeout" {
		t.Fatalf("timeout: %+v", e)
	}
	fault(fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultMalformed})
	if e := wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeAEATError); e.Detail != soap.CodeMalformedResponse {
		t.Fatalf("malformed: %+v", e)
	}
	h.fake.ClearFaults()
	if e := wantError(t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idAnnulled}), proto.CodeAEATError); e.AEATCode != "06" || e.ID != idAnnulled {
		t.Fatalf("annulled: %+v", e)
	}
}

func TestRevokedCertificate(t *testing.T) {
	h := start(t, setup{identity: fakeaeat.ClientRevoked})
	e := wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeCertRejected)
	if e.Detail != soap.CodeCertificateRevoked {
		t.Fatalf("revoked: %+v", e)
	}
}

// The fake only refuses certificates as revoked; the AEAT can also refuse
// them in other ways, with HTTP 401.
func TestEveryRefusedCertificateIsCertRejected(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		detail string
	}{
		{&soap.Fault{Code: soap.FaultClient, String: "Codigo[401].Certificado no valido"}, proto.CodeCertRejected, soap.CodeSOAPFault},
		{&aeat.StatusError{Status: http.StatusUnauthorized}, proto.CodeCertRejected, aeat.CodeHTTPStatus},
		{&soap.Fault{Code: soap.FaultServer, String: "Codigo[500].Error interno"}, proto.CodeAEATError, soap.CodeSOAPFault},
		{&aeat.StatusError{Status: http.StatusServiceUnavailable}, proto.CodeAEATError, aeat.CodeHTTPStatus},
	}
	for _, c := range cases {
		e := aeatError(c.err, idAccessed)
		if e.Code != c.code || e.Detail != c.detail || e.ID != idAccessed {
			t.Errorf("%v: got %+v, want %s/%s", c.err, e, c.code, c.detail)
		}
	}
}

func TestStatusAndPolicyMakeNoCall(t *testing.T) {
	h := start(t, setup{comparecer: "off", rate: 7})
	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	if st.Version != "test" || st.Environment != "dev" || st.Caller != userMe || st.Comparecer != "off" {
		t.Fatalf("status: %+v", st)
	}
	c := st.Certificate
	if c.Holder != "•••••001R" || c.KeyType != "RSA 2048" || c.NotAfter == "" || c.DaysLeft < 300 {
		t.Fatalf("certificate: %+v", c)
	}
	p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
	want := []string{proto.VerbList, proto.VerbShow, proto.VerbDownload, proto.VerbDeclarationsList, proto.VerbDeclarationsReceipt, proto.VerbNIFCheck, proto.VerbCertificatesDownload, proto.VerbStatus, proto.VerbPolicy}
	if p.Comparecer != "off" || p.Download != proto.DownloadOpenedOnly || p.RequestsPerMinute != 7 || !slices.Equal(p.Verbs, want) ||
		p.NIFCheck != "on" || p.NIFChecksPerHour != 20 || p.NIFChecksPerDay != 100 {
		t.Fatalf("policy: %+v", p)
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}
