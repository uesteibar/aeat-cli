package broker

import (
	"bytes"
	"crypto/tls"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// workstation asks about its request; committed(nonce) starts a new one.
var workstation = proto.EnrollArgs{Host: "workstation", User: "agent"}

func committed(nonce []byte) proto.EnrollArgs {
	a := workstation
	a.Commitment = proto.EncodeNonce(proto.Commitment(nonce))
	return a
}

// sendFrom sends one request with key, from the loopback address from
// (empty: the default one).
func sendFrom(t *testing.T, addr, from string, key tls.Certificate, verb string, args any) proto.Response {
	t.Helper()
	d := &net.Dialer{Timeout: 5 * time.Second}
	if from != "" {
		d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(from)}
	}
	conn, err := tls.DialWithDialer(d, "tcp", addr, &tls.Config{Certificates: []tls.Certificate{key}, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	return roundTrip(t, conn, request(t, verb, args))
}

func enrollFrom(t *testing.T, addr, from string, key tls.Certificate, args any) proto.Response {
	t.Helper()
	return sendFrom(t, addr, from, key, proto.VerbEnroll, args)
}

func revealFrom(t *testing.T, addr string, key tls.Certificate, nonce []byte) proto.Response {
	t.Helper()
	return sendFrom(t, addr, "", key, proto.VerbReveal, proto.RevealArgs{Nonce: proto.EncodeNonce(nonce)})
}

// commit starts a new request of key and returns the agent nonce and the
// broker nonce.
func commit(t *testing.T, addr, from string, key tls.Certificate) (agentNonce, brokerNonce []byte) {
	t.Helper()
	agentNonce = proto.NewNonce()
	res := decode[proto.EnrollResult](t, enrollFrom(t, addr, from, key, committed(agentNonce)))
	brokerNonce, ok := proto.ParseNonce(res.BrokerNonce)
	if res.State != proto.EnrollPending || !ok {
		t.Fatalf("a new request: %+v", res)
	}
	return agentNonce, brokerNonce
}

// enroll makes a request of key that waits for approval, as aeat connect
// does, and returns the code that the agent shows.
func enroll(t *testing.T, nw network, key tls.Certificate) string {
	t.Helper()
	agentNonce, brokerNonce := commit(t, nw.addr, "", key)
	if res := decode[proto.EnrollResult](t, revealFrom(t, nw.addr, key, agentNonce)); res.State != proto.EnrollPending {
		t.Fatalf("reveal: %+v", res)
	}
	serverFP, _ := proto.ParseFingerprint(nw.serverFP)
	return proto.EnrollmentCode(proto.Fingerprint(key.Leaf), serverFP, agentNonce, brokerNonce)
}

// enrollBroker starts a broker with a network listener and one approved
// caller that is not part of the test.
func enrollBroker(t *testing.T, clock *testClock) (*harness, network) {
	t.Helper()
	_, existing := newKey(t, shortDir(t), "existing")
	s, nw := networkSetup(t, setup{clock: clock}, existing)
	return start(t, s), nw
}

func (h *harness) pending() []proto.PendingRequest {
	h.t.Helper()
	return decode[proto.PendingResult](h.t, h.callAdmin(proto.VerbAdminPending, nil)).Requests
}

func TestEnrollmentFlow(t *testing.T) {
	clock := &testClock{}
	h, nw := enrollBroker(t, clock)
	_, agent := newKey(t, shortDir(t), "agent")

	// The agent commits to its nonce; the broker answers its own.
	agentNonce := proto.NewNonce()
	res := decode[proto.EnrollResult](t, enrollFrom(t, nw.addr, "", agent, committed(agentNonce)))
	expires, err := time.Parse(time.RFC3339, res.ExpiresAt)
	brokerNonce, ok := proto.ParseNonce(res.BrokerNonce)
	if res.State != proto.EnrollPending || res.Name != "" || err != nil || !ok {
		t.Fatalf("request: %+v %v", res, err)
	}
	// The agent has 2 minutes to reveal its nonce.
	if d := expires.Sub(clock.now()); d < time.Minute || d > 2*time.Minute {
		t.Fatalf("expires in %v", d)
	}
	// Before the reveal there is no code to approve.
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("pending before the reveal: %+v", p)
	}
	// With its code, the request waits 15 minutes from when it was made.
	revealed := decode[proto.EnrollResult](t, revealFrom(t, nw.addr, agent, agentNonce))
	if revealed.State != proto.EnrollPending || revealed.ExpiresAt != expires.Add(enrollTTL-unrevealedTTL).UTC().Format(time.RFC3339) {
		t.Fatalf("reveal: %+v", revealed)
	}
	res.ExpiresAt = revealed.ExpiresAt

	// The broker computes the code from what it saw, like the agent does.
	serverFP, _ := proto.ParseFingerprint(nw.serverFP)
	code := proto.EnrollmentCode(proto.Fingerprint(agent.Leaf), serverFP, agentNonce, brokerNonce)
	pending := h.pending()
	want := proto.PendingRequest{Code: code, Host: "workstation", User: "agent", Address: "127.0.0.1", Fingerprint: fingerprint(agent), ExpiresAt: res.ExpiresAt}
	if len(pending) != 1 || pending[0].RequestedAt == "" {
		t.Fatalf("pending: %+v", pending)
	}
	want.RequestedAt = pending[0].RequestedAt
	if pending[0] != want {
		t.Fatalf("pending: %+v, want %+v", pending[0], want)
	}

	// A pending key is not a caller yet.
	conn, _ := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{agent}})
	wantError(t, roundTrip(t, conn, request(t, proto.VerbStatus, nil)), proto.CodeNotCaller)

	// The administrator types the code as a person does.
	typed := strings.ToLower(strings.ReplaceAll(code, "-", ""))
	approved := decode[proto.PendingRequest](t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: typed}))
	if approved != want {
		t.Fatalf("approved: %+v", approved)
	}
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("still pending: %+v", p)
	}
	wantError(t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: code}), proto.CodeNotFound)

	// The admin tool writes the configuration and reloads it.
	rc := config.RemoteCaller{Name: approved.Host + "/" + approved.User, Fingerprint: approved.Fingerprint, Approved: "2026-12-11"}
	if err := config.AddRemoteCaller(h.config, rc, testUsers); err != nil {
		t.Fatal(err)
	}
	decode[proto.ReloadResult](t, h.callAdmin(proto.VerbAdminReload, nil))

	conn, _ = dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{agent}})
	if st := decode[proto.StatusResult](t, roundTrip(t, conn, request(t, proto.VerbStatus, nil))); st.Caller != rc.Name {
		t.Fatalf("status: %+v", st)
	}
	for _, args := range []proto.EnrollArgs{workstation, committed(proto.NewNonce())} {
		res = decode[proto.EnrollResult](t, enrollFrom(t, nw.addr, "", agent, args))
		if res != (proto.EnrollResult{State: proto.EnrollApproved, Name: rc.Name}) {
			t.Fatalf("after approval: %+v", res)
		}
	}

	// The log has the code from the reveal on: commitment, reveal, two
	// approvals, two questions after the approval.
	var codes []string
	for _, e := range h.auditEntries() {
		switch e["verb"] {
		case proto.VerbEnroll, proto.VerbReveal, proto.VerbAdminApprove:
			c, _ := e["code"].(string)
			codes = append(codes, c)
		}
	}
	if !slices.Equal(codes, []string{"", code, code, code, "", ""}) {
		t.Fatalf("codes in the audit log: %v", codes)
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

// The admin tool approves, then writes the configuration, then reloads. An
// agent that asks in between still waits: it must not be told to start
// again.
func TestApprovedRequestWaitsForTheReload(t *testing.T) {
	clock := &testClock{}
	h, nw := enrollBroker(t, clock)
	_, agent := newKey(t, shortDir(t), "agent")
	code := enroll(t, nw, agent)
	approved := decode[proto.PendingRequest](t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: code}))

	res := decode[proto.EnrollResult](t, enrollFrom(t, nw.addr, "", agent, workstation))
	if res.State != proto.EnrollPending || res.ExpiresAt != approved.ExpiresAt {
		t.Fatalf("between the approval and the reload: %+v", res)
	}
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("an approved request is still offered: %+v", p)
	}
	wantError(t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: code}), proto.CodeNotFound)

	rc := config.RemoteCaller{Name: approved.Host + "/" + approved.User, Fingerprint: approved.Fingerprint, Approved: "2026-12-11"}
	if err := config.AddRemoteCaller(h.config, rc, testUsers); err != nil {
		t.Fatal(err)
	}
	decode[proto.ReloadResult](t, h.callAdmin(proto.VerbAdminReload, nil))
	res = decode[proto.EnrollResult](t, enrollFrom(t, nw.addr, "", agent, workstation))
	if res != (proto.EnrollResult{State: proto.EnrollApproved, Name: rc.Name}) {
		t.Fatalf("after the reload: %+v", res)
	}
}

func TestEnrollmentRequestRules(t *testing.T) {
	clock := &testClock{}
	h, nw := enrollBroker(t, clock)
	_, agent := newKey(t, shortDir(t), "agent")

	nonce := proto.EncodeNonce(proto.Commitment(proto.NewNonce()))
	for _, args := range []any{
		nil,
		proto.EnrollArgs{Host: "", User: "agent", Commitment: nonce},
		proto.EnrollArgs{Host: "work station", User: "agent", Commitment: nonce},
		proto.EnrollArgs{Host: "workstation", User: "agent/root", Commitment: nonce},
		proto.EnrollArgs{Host: strings.Repeat("a", 65), User: "agent", Commitment: nonce},
		proto.EnrollArgs{Host: "workstation", User: "agent", Commitment: nonce[2:]},
		proto.EnrollArgs{Host: "workstation", User: "agent", Commitment: "SHA256:" + nonce},
		map[string]string{"host": "workstation", "user": "agent", "commitment": nonce, "code": "K7QF-2M9D"},
	} {
		wantError(t, enrollFrom(t, nw.addr, "", agent, args), proto.CodeInvalidArgument)
	}
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("invalid requests are pending: %+v", p)
	}

	// Without a commitment a key only asks about its request, and a key with
	// no request has nothing to reveal.
	wantError(t, enrollFrom(t, nw.addr, "", agent, workstation), proto.CodeNotFound)
	wantError(t, revealFrom(t, nw.addr, agent, proto.NewNonce()), proto.CodeNotFound)
	wantError(t, sendFrom(t, nw.addr, "", agent, proto.VerbReveal, proto.RevealArgs{Nonce: "abc"}), proto.CodeInvalidArgument)

	// Asking again returns the same request; it does not live longer. A
	// request is revealed once.
	code := enroll(t, nw, agent)
	pending := h.pending()
	clock.advance(time.Minute)
	again := decode[proto.EnrollResult](t, enrollFrom(t, nw.addr, "", agent, workstation))
	if again != (proto.EnrollResult{State: proto.EnrollPending, ExpiresAt: pending[0].ExpiresAt}) || h.lastAudit()["code"] != code {
		t.Fatalf("again: %+v, pending %+v", again, pending)
	}
	wantError(t, revealFrom(t, nw.addr, agent, proto.NewNonce()), proto.CodeNotFound)
	if p := h.pending(); len(p) != 1 || p[0] != pending[0] {
		t.Fatalf("pending %+v, was %+v", p, pending)
	}

	// After 15 minutes it is gone.
	clock.advance(14 * time.Minute)
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("expired requests are pending: %+v", p)
	}
	wantError(t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: code}), proto.CodeNotFound)
	wantError(t, enrollFrom(t, nw.addr, "", agent, workstation), proto.CodeNotFound)

	for _, code := range []string{"", "K7QF-2M9", "K7QF-2M9DX", "K7QF-2M9U"} {
		wantError(t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: code}), proto.CodeInvalidArgument)
	}
	wantError(t, h.callAdmin(proto.VerbAdminPending, map[string]any{"all": true}), proto.CodeInvalidArgument)
}

func TestEnrollmentLimits(t *testing.T) {
	clock := &testClock{}
	_, nw := enrollBroker(t, clock)
	dir := shortDir(t)
	var keys []tls.Certificate
	for _, name := range []string{"k0", "k1", "k2", "k3", "k4", "k5"} {
		_, k := newKey(t, dir, name)
		keys = append(keys, k)
	}
	refusedFrom := func(from string, key tls.Certificate) {
		t.Helper()
		e := wantError(t, enrollFrom(t, nw.addr, from, key, committed(proto.NewNonce())), proto.CodeRateLimited)
		if e.Detail != proto.DetailEnrollments || e.RetryAfterSeconds < 1 {
			t.Fatalf("%+v", e)
		}
	}

	// Three new requests for each address in 15 minutes.
	for _, k := range keys[:3] {
		commit(t, nw.addr, "127.0.0.1", k)
	}
	refusedFrom("127.0.0.1", keys[3])

	// Five requests at most, from any address. A request that failed its
	// reveal, or that a new commitment replaced, keeps its place until it
	// expires: each broker nonce is one try at a code.
	commit(t, nw.addr, "127.0.0.2", keys[3])
	wantError(t, revealFrom(t, nw.addr, keys[3], proto.NewNonce()), proto.CodeInvalidArgument)
	commit(t, nw.addr, "127.0.0.2", keys[4])
	refusedFrom("127.0.0.2", keys[4])
	refusedFrom("127.0.0.3", keys[5])

	// Expired requests free their places.
	clock.advance(16 * time.Minute)
	commit(t, nw.addr, "127.0.0.1", keys[5])
}

// A request that the agent never revealed holds its place for 2 minutes,
// and root sees the places such requests hold.
func TestUnrevealedRequestsHoldPlacesBriefly(t *testing.T) {
	clock := &testClock{}
	h, nw := enrollBroker(t, clock)
	dir := shortDir(t)
	var keys []tls.Certificate
	for _, name := range []string{"k0", "k1", "k2", "k3", "k4", "k5"} {
		_, k := newKey(t, dir, name)
		keys = append(keys, k)
	}
	started := clock.now()
	revealed := enroll(t, nw, keys[0])
	commit(t, nw.addr, "127.0.0.1", keys[1])
	commit(t, nw.addr, "127.0.0.1", keys[2])
	commit(t, nw.addr, "127.0.0.2", keys[3])
	commit(t, nw.addr, "127.0.0.2", keys[4])

	res := decode[proto.PendingResult](t, h.callAdmin(proto.VerbAdminPending, nil))
	first, err := time.Parse(time.RFC3339, res.HeldExpiresAt)
	if len(res.Requests) != 1 || res.Requests[0].Code != revealed || res.Held != 4 || err != nil ||
		first.Before(started.Add(2*time.Minute-time.Second)) || first.After(clock.now().Add(2*time.Minute)) {
		t.Fatalf("pending: %+v, %v", res, err)
	}
	wantError(t, enrollFrom(t, nw.addr, "127.0.0.3", keys[5], committed(proto.NewNonce())), proto.CodeRateLimited)

	clock.advance(2 * time.Minute)
	commit(t, nw.addr, "127.0.0.3", keys[5])
	res = decode[proto.PendingResult](t, h.callAdmin(proto.VerbAdminPending, nil))
	if len(res.Requests) != 1 || res.Requests[0].Code != revealed || res.Held != 1 {
		t.Fatalf("2 minutes later, pending: %+v", res)
	}
}

func TestRevealMustMatchTheCommitment(t *testing.T) {
	h, nw := enrollBroker(t, &testClock{})
	_, agent := newKey(t, shortDir(t), "agent")
	agentNonce, _ := commit(t, nw.addr, "", agent)

	wantError(t, revealFrom(t, nw.addr, agent, proto.NewNonce()), proto.CodeInvalidArgument)
	// The request is dropped: the right nonce comes too late.
	wantError(t, revealFrom(t, nw.addr, agent, agentNonce), proto.CodeNotFound)
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("pending: %+v", p)
	}
}

func TestNewCommitmentReplacesTheRequest(t *testing.T) {
	h, nw := enrollBroker(t, &testClock{})
	_, agent := newKey(t, shortDir(t), "agent")
	first := enroll(t, nw, agent)
	second := enroll(t, nw, agent)
	if p := h.pending(); first == second || len(p) != 1 || p[0].Code != second {
		t.Fatalf("codes %s then %s, pending %+v", first, second, p)
	}
	wantError(t, h.callAdmin(proto.VerbAdminApprove, proto.ApproveArgs{Code: first}), proto.CodeNotFound)
}

// A client certificate whose signature does not verify is refused in the
// handshake: the broker talks only to keys that signed their own
// certificate.
func TestForgedClientCertificatesGetNoAnswer(t *testing.T) {
	h, nw := enrollBroker(t, &testClock{})
	_, agent := newKey(t, shortDir(t), "agent")
	der := bytes.Clone(agent.Certificate[0])
	der[len(der)-1] ^= 0xff
	forged := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: agent.PrivateKey}

	conn, err := tls.Dial("tcp", nw.addr, &tls.Config{Certificates: []tls.Certificate{forged}, InsecureSkipVerify: true})
	if err == nil {
		conn.SetDeadline(time.Now().Add(safetyNet))
		conn.Write(request(t, proto.VerbEnroll, workstation))
		conn.CloseWrite()
		_, err = proto.ReadResponse(conn, proto.MaxResponseBytes)
		conn.Close()
	}
	if err == nil {
		t.Fatal("the broker answered a forged certificate")
	}
	if p := h.pending(); len(p) != 0 {
		t.Fatalf("pending: %+v", p)
	}
}
