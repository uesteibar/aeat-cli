package broker

import (
	"bytes"
	"cmp"
	"crypto/x509"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// Limits of enrollment (lever 2). Requests live in memory only: a restart
// drops them, and the agent asks again.
const (
	enrollTTL          = 15 * time.Minute
	unrevealedTTL      = 2 * time.Minute // a request whose nonce never came
	maxPendingRequests = 5
	maxRequestsPerAddr = 3 // new requests from one address in enrollTTL
)

// A request starts with the commitment of the agent and the broker nonce.
// It has a code once the agent reveals its nonce; only then can it be
// approved.
type pendingRequest struct {
	code        string // empty until the reveal
	host, user  string
	address     string
	fingerprint string
	commitment  []byte
	brokerNonce []byte
	requested   time.Time
	expires     time.Time
	// approved: the administrator approved it, and the key is not in the
	// configuration yet. The admin tool writes it and reloads after the
	// approval; until then the agent still waits.
	approved bool
}

func (r *pendingRequest) public() proto.PendingRequest {
	return proto.PendingRequest{
		Code:        r.code,
		Host:        r.host,
		User:        r.user,
		Address:     r.address,
		Fingerprint: r.fingerprint,
		RequestedAt: r.requested.UTC().Format(time.RFC3339),
		ExpiresAt:   r.expires.UTC().Format(time.RFC3339),
	}
}

// enrollments holds the requests that wait for approval, one for each key.
//
// Each broker nonce is one try at a request code. A request that fails its
// reveal, or that a new commitment of the same key replaces, is dropped but
// keeps its place until it expires, so the limits count every try.
type enrollments struct {
	mu      sync.Mutex
	byKey   map[string]*pendingRequest
	held    []time.Time            // when the places of dropped requests become free
	created map[string][]time.Time // by address: when its recent requests were made
}

func newEnrollments() *enrollments {
	return &enrollments{byKey: map[string]*pendingRequest{}, created: map[string][]time.Time{}}
}

// prune drops expired requests and places, and the request times of an
// address older than enrollTTL. The caller holds mu.
func (e *enrollments) prune(now time.Time) {
	for k, r := range e.byKey {
		if !now.Before(r.expires) {
			delete(e.byKey, k)
		}
	}
	e.held = slices.DeleteFunc(e.held, func(t time.Time) bool { return !now.Before(t) })
	for addr, times := range e.created {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return !now.Before(t.Add(enrollTTL)) })
		if len(times) == 0 {
			delete(e.created, addr)
		} else {
			e.created[addr] = times
		}
	}
}

// start makes a new request for the key of r. A request of the same key
// that is already there is dropped.
func (e *enrollments) start(r pendingRequest, now time.Time) (pendingRequest, *proto.Error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(now)
	if times := e.created[r.address]; len(times) >= maxRequestsPerAddr {
		return pendingRequest{}, tooManyEnrollments(times[0].Add(enrollTTL).Sub(now))
	}
	if len(e.byKey)+len(e.held) >= maxPendingRequests {
		first := now.Add(enrollTTL)
		for _, p := range e.byKey {
			first = minTime(first, p.expires)
		}
		for _, t := range e.held {
			first = minTime(first, t)
		}
		return pendingRequest{}, tooManyEnrollments(first.Sub(now))
	}
	if old, ok := e.byKey[r.fingerprint]; ok {
		e.drop(old)
	}
	r.requested, r.expires = now, now.Add(unrevealedTTL)
	e.byKey[r.fingerprint] = &r
	e.created[r.address] = append(e.created[r.address], now)
	return r, nil
}

// drop takes r out of the list; its place stays taken until it expires.
// The caller holds mu.
func (e *enrollments) drop(r *pendingRequest) {
	delete(e.byKey, r.fingerprint)
	e.held = append(e.held, r.expires)
}

// reveal checks the agent nonce of the request of key against its
// commitment and computes the code. A nonce that does not match drops the
// request.
func (e *enrollments) reveal(key string, callerFP, brokerFP, nonce []byte, now time.Time) (pendingRequest, *proto.Error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(now)
	r, ok := e.byKey[key]
	if !ok || r.code != "" {
		return pendingRequest{}, proto.Errorf(proto.CodeNotFound, "no request of this key waits for its nonce; run aeat connect again")
	}
	if !bytes.Equal(proto.Commitment(nonce), r.commitment) {
		e.drop(r)
		return pendingRequest{}, proto.Errorf(proto.CodeInvalidArgument, "the nonce does not match the commitment: the request is dropped")
	}
	r.code = proto.EnrollmentCode(callerFP, brokerFP, nonce, r.brokerNonce)
	r.expires = r.requested.Add(enrollTTL)
	return *r, nil
}

// waiting returns the request of key if it has a code.
func (e *enrollments) waiting(key string, now time.Time) (pendingRequest, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(now)
	r, ok := e.byKey[key]
	if !ok || r.code == "" {
		return pendingRequest{}, false
	}
	return *r, true
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func tooManyEnrollments(wait time.Duration) *proto.Error {
	e := proto.Errorf(proto.CodeRateLimited, "too many enrollment requests; retry in %d seconds", retryAfterSeconds(wait))
	e.Detail, e.RetryAfterSeconds = proto.DetailEnrollments, retryAfterSeconds(wait)
	return e
}

func (e *enrollments) forget(fingerprint string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.byKey, fingerprint)
}

// list returns the requests that root can approve, and the places that
// the others hold: requests not revealed yet, dropped ones, and approved
// ones whose key is not a caller yet.
func (e *enrollments) list(now time.Time) proto.PendingResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(now)
	out := []proto.PendingRequest{}
	held := slices.Clone(e.held)
	for _, r := range e.byKey {
		if r.code != "" && !r.approved {
			out = append(out, r.public())
		} else {
			held = append(held, r.expires)
		}
	}
	slices.SortFunc(out, func(a, b proto.PendingRequest) int {
		return cmp.Or(cmp.Compare(a.RequestedAt, b.RequestedAt), cmp.Compare(a.Code, b.Code))
	})
	res := proto.PendingResult{Requests: out, Held: len(held)}
	if len(held) > 0 {
		res.HeldExpiresAt = slices.MinFunc(held, time.Time.Compare).UTC().Format(time.RFC3339)
	}
	return res
}

// approve takes the request with code out of the list that root sees. It
// stays, approved, until the key is a caller or it expires, so the agent
// that asks before the reload still waits. Two requests with the same code
// approve nothing.
func (e *enrollments) approve(code string, now time.Time) (proto.PendingRequest, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prune(now)
	var found *pendingRequest
	for _, r := range e.byKey {
		if r.code == code && !r.approved {
			if found != nil {
				return proto.PendingRequest{}, false
			}
			found = r
		}
	}
	if found == nil {
		return proto.PendingRequest{}, false
	}
	found.approved = true
	return found.public(), true
}

// enroll answers enroll.request on the network listener. An approved key
// learns its name. A commitment starts a new request and gets the broker
// nonce; without one, the key learns whether its request still waits.
func (b *Broker) enroll(cfg *config.Config, p peer, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.EnrollArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	if !config.ValidNamePart(args.Host) || !config.ValidNamePart(args.User) {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "host and user: 1 to 64 letters, digits, '.', '_' or '-'")
	}
	commitment, ok := proto.ParseNonce(args.Commitment)
	if args.Commitment != "" && !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "commitment: the SHA-256 of the client nonce, in %d hex digits", 2*proto.NonceSize)
	}
	if rc, ok := cfg.RemoteCaller(p.key); ok {
		b.enrollments.forget(p.key)
		return proto.EnrollResult{State: proto.EnrollApproved, Name: rc.Name}, nil
	}
	now := b.opts.Clock()
	if commitment == nil {
		r, ok := b.enrollments.waiting(p.key, now)
		if !ok {
			return nil, proto.Errorf(proto.CodeNotFound, "no request of this key waits for approval; run aeat connect again")
		}
		rec.Code = r.code
		return proto.EnrollResult{State: proto.EnrollPending, ExpiresAt: r.expires.UTC().Format(time.RFC3339)}, nil
	}
	r, perr := b.enrollments.start(pendingRequest{
		host:        args.Host,
		user:        args.User,
		address:     p.host(),
		fingerprint: p.key,
		commitment:  commitment,
		brokerNonce: proto.NewNonce(),
	}, now)
	if perr != nil {
		return nil, perr
	}
	return proto.EnrollResult{
		State:       proto.EnrollPending,
		ExpiresAt:   r.expires.UTC().Format(time.RFC3339),
		BrokerNonce: proto.EncodeNonce(r.brokerNonce),
	}, nil
}

// reveal answers enroll.reveal: the agent nonce of the new request of the
// key. From now on the request has a code and the administrator sees it.
func (b *Broker) reveal(p peer, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.RevealArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	nonce, ok := proto.ParseNonce(args.Nonce)
	if !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "nonce: %d hex digits", 2*proto.NonceSize)
	}
	callerFP, _ := proto.ParseFingerprint(p.key)
	r, perr := b.enrollments.reveal(p.key, callerFP, b.serverFP, nonce, b.opts.Clock())
	if perr != nil {
		return nil, perr
	}
	rec.Code = r.code
	return proto.EnrollResult{State: proto.EnrollPending, ExpiresAt: r.expires.UTC().Format(time.RFC3339)}, nil
}

func (b *Broker) approve(req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.ApproveArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	code, ok := proto.NormalizeCode(args.Code)
	if !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "a request code has 8 characters, like K7QF-2M9D")
	}
	rec.Code = code
	r, ok := b.enrollments.approve(code, b.opts.Clock())
	if !ok {
		return nil, proto.Errorf(proto.CodeNotFound, "no pending request with the code %s", code)
	}
	return r, nil
}

// verifySelfSigned refuses a client certificate whose own signature does
// not verify. The broker pins key fingerprints and checks no chain; it
// still talks only to keys that signed their own certificate.
func verifySelfSigned(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return errors.New("broker: no client certificate")
	}
	c, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return err
	}
	return c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
}
