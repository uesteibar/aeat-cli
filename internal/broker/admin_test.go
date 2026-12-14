package broker

import (
	"os"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Setup proves the installed broker with admin.selftest: one read-only
// Consulta, never an Acceso.
func TestSelftestCountsPendingNotifications(t *testing.T) {
	h := start(t, setup{})
	list := decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{Pending: true}))
	var want proto.SelftestResult
	for _, it := range list.Items {
		if it.Type != proto.KindNotification || it.State != proto.StatePending {
			continue
		}
		want.Pending++
		if want.FirstDeadline == "" || it.Deadline.LastDay < want.FirstDeadline {
			want.FirstDeadline = it.Deadline.LastDay
		}
	}
	if want.Pending == 0 {
		t.Fatal("test setup: the fake has no pending notification")
	}
	before := len(h.fake.Calls())

	got := decode[proto.SelftestResult](t, h.callAdmin(proto.VerbAdminSelftest, nil))
	if got.Pending != want.Pending || got.FirstDeadline != want.FirstDeadline {
		t.Fatalf("selftest = %+v, want %+v", got, want)
	}
	if got.Certificate.Holder != "•••••001R" {
		t.Fatalf("certificate: %+v", got.Certificate)
	}
	calls := h.fake.Calls()[before:]
	if len(calls) == 0 {
		t.Fatal("no call to the AEAT")
	}
	for _, c := range calls {
		if c.Operation != soap.ServiceConsulta {
			t.Fatalf("selftest called %s", c.Operation)
		}
	}
}

func TestSelftestWithoutPendingNotifications(t *testing.T) {
	empty := fakeaeat.Default()
	empty.Items = nil
	h := start(t, setup{scenario: empty})
	got := decode[proto.SelftestResult](t, h.callAdmin(proto.VerbAdminSelftest, nil))
	if got.Pending != 0 || got.FirstDeadline != "" {
		t.Fatalf("selftest = %+v", got)
	}
}

func TestSelftestRevokedCertificate(t *testing.T) {
	h := start(t, setup{identity: fakeaeat.ClientRevoked})
	wantError(t, h.callAdmin(proto.VerbAdminSelftest, nil), proto.CodeCertRejected)
}

// A user who is neither root nor the broker user gets not_admin, whatever
// the request is.
func TestTheAdminSocketRefusesOtherUsersBeforeReadingTheRequest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may always use the admin socket")
	}
	h := start(t, setup{brokerUser: uint32(os.Geteuid()) + 1})
	for name, raw := range map[string][]byte{
		"a valid request":     request(t, proto.VerbStatus, nil),
		"a malformed request": []byte(`{"v":1,"verb":`),
		"an unknown field":    []byte(`{"v":1,"verb":"status","extra":true}`),
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, roundTrip(t, dialUnix(t, h.admin), raw), proto.CodeNotAdmin)
		})
	}
}

// Root reads the state of the broker on the admin socket, for aeat setup
// and aeat doctor, without being a caller.
func TestStatusOnTheAdminSocket(t *testing.T) {
	h := start(t, setup{local: `local = ["other"]`})
	st := decode[proto.StatusResult](t, h.callAdmin(proto.VerbStatus, nil))
	if st.Comparecer != "off" || st.Certificate.Holder != "•••••001R" {
		t.Fatalf("status: %+v", st)
	}
	wantError(t, h.callAdmin(proto.VerbList, proto.ListArgs{}), proto.CodeInvalidArgument)
}
