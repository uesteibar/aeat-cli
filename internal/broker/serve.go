package broker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/user"
	"strconv"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Bounds of one connection.
const (
	readTimeout      = 10 * time.Second // TLS handshake and request
	handshakeTimeout = 5 * time.Second  // network: TLS handshake alone
	writeTimeout     = 60 * time.Second // response, with up to two PDFs
	maxConns         = 64               // at the same time, per listener
	maxAddrConns     = 4                // network: at the same time, per remote address
	maxUIDConns      = 16               // caller socket: at the same time, per user
	maxAdminConns    = 4
	probeEvery       = time.Second // while a verb runs: is the caller still there?
)

// probe is what the broker writes while a verb runs. JSON allows spaces
// before a value, so the caller skips it. On a closed connection the
// write fails: at once on a Unix socket, at the second probe on TCP.
var probe = []byte(" ")

type listenerKind string

const (
	kindLocal   listenerKind = "local"
	kindAdmin   listenerKind = "admin"
	kindNetwork listenerKind = "network"
)

// peer is the other end of a connection, as the kernel or TLS proved it.
type peer struct {
	kind    listenerKind
	uid     uint32 // local and admin
	pid     int32
	process string
	remote  string // network: address
	key     string // network: certificate fingerprint
}

// Run serves until ctx ends, then waits for the requests in progress. It
// calls ready, when not nil, once every listener is open.
func (b *Broker) Run(ctx context.Context, ready func()) error {
	cfg, _ := b.snapshot()
	acts, err := activated(b.opts.Getenv, b.activationStart)
	if err != nil {
		return err
	}
	var listeners []net.Listener
	closeAll := func() {
		for _, l := range listeners {
			l.Close()
		}
		for _, l := range acts {
			l.Close()
		}
	}
	callers := acts[FDNameBroker]
	if callers == nil {
		l, err := bindUnix(cfg.Listen.Socket, socketMode(cfg, b.adminUID))
		if err != nil {
			closeAll()
			return err
		}
		listeners = append(listeners, l)
		callers = l
		b.mu.Lock()
		b.boundSocket = cfg.Listen.Socket
		b.mu.Unlock()
	}
	admin := acts[FDNameAdmin]
	if admin == nil {
		l, err := bindUnix(cfg.Listen.AdminSocket, modeOwnerOnly)
		if err != nil {
			closeAll()
			return err
		}
		listeners = append(listeners, l)
		admin = l
	}
	var network net.Listener
	if cfg.Listen.Network != "" {
		network, err = net.Listen("tcp", cfg.Listen.Network)
		if err != nil {
			closeAll()
			return fmt.Errorf("broker: %w", err)
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errc := make(chan error, 3)
	serve := func(l net.Listener, kind listenerKind, limit int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errc <- b.serve(ctx, l, kind, limit)
		}()
	}
	serve(callers, kindLocal, maxConns)
	serve(admin, kindAdmin, maxAdminConns)
	if network != nil {
		serve(network, kindNetwork, maxConns)
		b.log.Printf("listening on %s", network.Addr())
	}
	b.log.Printf("serving %s in %s", b.identity.Summary.MaskedNIF, cfg.Environment)
	if ready != nil {
		ready()
	}
	var first error
	select {
	case <-ctx.Done():
	case first = <-errc:
		cancel()
	}
	wg.Wait()
	b.mu.Lock()
	b.boundSocket = ""
	b.mu.Unlock()
	return first
}

func (b *Broker) serve(ctx context.Context, l net.Listener, kind listenerKind, limit int) error {
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, limit)
	perOwner := newOwnerSlots(ownerLimit(kind))
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		conn, err := l.Accept()
		if err != nil {
			<-slots
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return fmt.Errorf("broker: %s listener: %w", kind, err)
		}
		// One remote address, or one local user, may not hold every
		// slot before it sends a request.
		owner := connOwner(conn, kind)
		if owner != "" && !perOwner.take(owner) {
			conn.Close()
			<-slots
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if owner != "" {
				defer perOwner.release(owner)
			}
			b.handle(conn, kind)
		}()
	}
}

// ownerLimit is the most connections of one owner at the same time on a
// listener of kind.
func ownerLimit(kind listenerKind) int {
	if kind == kindNetwork {
		return maxAddrConns
	}
	return maxUIDConns
}

// connOwner is who the slot of conn counts for: the remote address on
// the network listener, the user on the caller socket. It is "" for a
// connection without a limit by owner: the admin socket, and a local
// peer that the kernel does not name, which handle refuses.
func connOwner(conn net.Conn, kind listenerKind) string {
	switch kind {
	case kindNetwork:
		return peer{remote: conn.RemoteAddr().String()}.host()
	case kindLocal:
		uc, ok := conn.(*net.UnixConn)
		if !ok {
			return ""
		}
		uid, _, err := peerCred(uc)
		if err != nil {
			return ""
		}
		return strconv.FormatUint(uint64(uid), 10)
	}
	return ""
}

// ownerSlots counts the open connections of each owner: a remote address
// or a user.
type ownerSlots struct {
	mu    sync.Mutex
	limit int
	open  map[string]int
}

func newOwnerSlots(limit int) *ownerSlots {
	return &ownerSlots{limit: limit, open: map[string]int{}}
}

// take reserves a slot of owner; false when owner has none left.
func (a *ownerSlots) take(owner string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open[owner] >= a.limit {
		return false
	}
	a.open[owner]++
	return true
}

func (a *ownerSlots) release(owner string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open[owner]--; a.open[owner] <= 0 {
		delete(a.open, owner)
	}
}

// handle answers one request. The order is fixed: who is the peer, the rate
// limit, the request, the caller list, the verb.
func (b *Broker) handle(conn net.Conn, kind listenerKind) {
	defer conn.Close()
	if kind == kindNetwork {
		conn.SetDeadline(b.opts.Clock().Add(handshakeTimeout))
	} else {
		conn.SetDeadline(b.opts.Clock().Add(readTimeout))
	}
	remote := conn.RemoteAddr().String()
	conn, p, err := b.identify(conn, kind)
	if err != nil {
		b.log.Printf("%s connection: %v", kind, err)
		b.audit.write(b.failedConnectionEntry(kind, remote))
		return
	}
	if kind == kindNetwork {
		conn.SetDeadline(b.opts.Clock().Add(readTimeout))
	}
	req, readErr := proto.ReadRequest(conn)
	cfg, limits := b.snapshot()
	rec := b.newAuditEntry(p, req)
	ctx, stop := watchCaller(conn, b.onCallerGone)
	resp := b.respond(ctx, cfg, limits, p, req, readErr, &rec)
	if stop() {
		if !resp.OK {
			rec.Result = auditCallerGone
		}
		b.audit.write(rec)
		return
	}
	b.audit.write(rec)
	conn.SetDeadline(b.opts.Clock().Add(writeTimeout))
	if err := proto.WriteResponse(conn, resp); err != nil {
		b.log.Printf("%s connection: write: %v", kind, err)
	}
}

// watchCaller probes conn every probeEvery. The context ends when a probe
// fails: the caller closed the connection, or the CLI gave up. stop ends
// the watch, says whether the caller has gone, and returns only when
// nothing writes to conn any more. onGone, if any, runs once when the
// context ends for that reason.
func watchCaller(conn net.Conn, onGone func()) (ctx context.Context, stop func() (gone bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	done, finished := make(chan struct{}), make(chan struct{})
	gone := false
	go func() {
		defer close(finished)
		tick := time.NewTicker(probeEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
			}
			conn.SetWriteDeadline(time.Now().Add(probeEvery))
			if _, err := conn.Write(probe); err != nil {
				gone = true
				cancel()
				if onGone != nil {
					onGone()
				}
				return
			}
		}
	}()
	return ctx, func() bool {
		close(done)
		<-finished
		cancel()
		return gone
	}
}

func (b *Broker) identify(conn net.Conn, kind listenerKind) (net.Conn, peer, error) {
	p := peer{kind: kind}
	if kind == kindNetwork {
		tc := tls.Server(conn, b.tlsConfig())
		if err := tc.Handshake(); err != nil {
			return nil, p, err
		}
		certs := tc.ConnectionState().PeerCertificates
		if len(certs) == 0 {
			return nil, p, errors.New("no client certificate")
		}
		p.key = proto.FormatFingerprint(proto.Fingerprint(certs[0]))
		p.remote = conn.RemoteAddr().String()
		return tc, p, nil
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, p, fmt.Errorf("unexpected connection %T", conn)
	}
	uid, pid, err := peerCred(uc)
	if err != nil {
		return nil, p, err
	}
	p.uid, p.pid, p.process = uid, pid, processName(pid)
	return conn, p, nil
}

// failedConnectionEntry is the audit line of a connection that failed
// before a request: a TLS handshake, or a local peer the kernel did not
// name. It has no verb.
func (b *Broker) failedConnectionEntry(kind listenerKind, remote string) auditEntry {
	e := auditEntry{
		Time:     b.opts.Clock().UTC().Format(time.RFC3339Nano),
		Listener: string(kind),
		Result:   auditPeerUnknown,
		Holder:   b.identity.Summary.MaskedNIF,
	}
	if kind == kindNetwork {
		e.Remote, e.Result = remote, auditHandshakeFailed
	}
	return e
}

func (b *Broker) newAuditEntry(p peer, req proto.Request) auditEntry {
	e := auditEntry{
		Time:     b.opts.Clock().UTC().Format(time.RFC3339Nano),
		Listener: string(p.kind),
		Verb:     req.Verb,
		Holder:   b.identity.Summary.MaskedNIF,
	}
	if p.kind == kindNetwork {
		e.Remote, e.Key = p.remote, p.key
	} else {
		uid := p.uid
		e.UID, e.PID, e.Process = &uid, p.pid, p.process
	}
	// The item, also for refused requests, when the arguments name a
	// valid one.
	var args struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(req.Args, &args) == nil && soap.ValidIdentifier(args.ID) {
		e.ID = args.ID
	}
	return e
}

// limitKey: one bucket per local user, per known key, and per address for
// keys the broker does not know, which cost nothing to make.
func limitKey(cfg *config.Config, p peer) string {
	if p.kind != kindNetwork {
		return "uid:" + strconv.FormatUint(uint64(p.uid), 10)
	}
	if _, ok := cfg.RemoteCaller(p.key); ok {
		return "key:" + p.key
	}
	return "ip:" + p.host()
}

// host is the IP address of a network peer.
func (p peer) host() string {
	host, _, err := net.SplitHostPort(p.remote)
	if err != nil {
		return p.remote
	}
	return host
}

func (b *Broker) respond(ctx context.Context, cfg *config.Config, limits *limiter, p peer, req proto.Request, readErr error, rec *auditEntry) proto.Response {
	result, perr, known := b.decide(ctx, cfg, limits, p, req, readErr, rec)
	var resp proto.Response
	if perr == nil {
		var err error
		resp, err = proto.Success(result)
		if err != nil {
			perr = proto.Errorf(proto.CodeInternal, "encode the result")
		}
	}
	if perr != nil {
		resp = proto.Fail(perr)
		rec.Result, rec.Step = perr.Code, perr.Step
		if rec.AEATCode == "" {
			rec.AEATCode = perr.AEATCode
		}
	} else if rec.Result == "" {
		// A verb may name a success more closely, as a certificate that
		// is pending or denied.
		rec.Result = auditResultOK
	}
	if known {
		resp.Warnings = b.warnings()
	}
	return resp
}

// decide runs the checks and the verb. known says that the peer passed the
// caller list.
func (b *Broker) decide(ctx context.Context, cfg *config.Config, limits *limiter, p peer, req proto.Request, readErr error, rec *auditEntry) (any, *proto.Error, bool) {
	rec.Caller = b.peerName(p)
	// The admin socket says who may use it before it reads anything.
	if p.kind == kindAdmin && p.uid != 0 && p.uid != b.adminUID {
		return nil, proto.Errorf(proto.CodeNotAdmin, "only root or the broker user may use the admin socket"), false
	}
	if p.kind != kindAdmin {
		if ok, wait := limits.allow(limitKey(cfg, p), b.opts.Clock()); !ok {
			e := proto.Errorf(proto.CodeRateLimited, "too many requests; retry in %d seconds", retryAfterSeconds(wait))
			e.Detail, e.RetryAfterSeconds = proto.DetailRequests, retryAfterSeconds(wait)
			return nil, e, false
		}
	}
	if readErr != nil {
		return nil, asProtoError(readErr), false
	}
	caller := limitKey(cfg, p)
	switch p.kind {
	case kindAdmin:
		ctx, perr := b.authorize(ctx, cfg, caller, req)
		if perr != nil {
			return nil, perr, false
		}
		result, perr := b.admin(ctx, cfg, req, rec)
		return result, perr, false
	case kindNetwork:
		rc, ok := cfg.RemoteCaller(p.key)
		if ok {
			rec.Caller = rc.Name
		}
		switch req.Verb {
		case proto.VerbEnroll:
			result, perr := b.enroll(cfg, p, req, rec)
			return result, perr, ok
		case proto.VerbReveal:
			result, perr := b.reveal(p, req, rec)
			return result, perr, ok
		}
		if !ok {
			e := proto.Errorf(proto.CodeNotCaller, "this key is not a caller of the broker")
			e.Caller = p.key
			return nil, e, false
		}
	default:
		name, ok := cfg.LocalCaller(p.uid)
		if !ok {
			e := proto.Errorf(proto.CodeNotCaller, "the user %s is not a caller of the broker", rec.Caller)
			e.Caller = rec.Caller
			return nil, e, false
		}
		if name != "" {
			rec.Caller = name
		}
	}
	if req.Verb == proto.VerbLock {
		if perr := noArgs(req); perr != nil {
			return nil, perr, true
		}
		return proto.LockResult{Forgotten: b.kept.forget(caller, b.opts.Clock())}, nil, true
	}
	ctx, perr := b.authorize(ctx, cfg, caller, req)
	if perr != nil {
		return nil, perr, true
	}
	result, perr := b.verb(ctx, cfg, req, rec)
	return result, perr, true
}

// verb runs one verb. ctx ends when the caller goes away.
func (b *Broker) verb(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	switch req.Verb {
	case proto.VerbList:
		return b.list(ctx, cfg, req)
	case proto.VerbShow:
		return b.show(ctx, cfg, req, rec)
	case proto.VerbDownload:
		return b.download(ctx, cfg, req, rec)
	case proto.VerbComparecer:
		return b.comparecer(ctx, cfg, req, rec)
	case proto.VerbStatus:
		return b.status(cfg, req, rec.Caller)
	case proto.VerbPolicy:
		return b.policy(cfg, req)
	case proto.VerbNIFCheck:
		return b.nifCheck(ctx, cfg, req, rec)
	case proto.VerbDeclarationsList:
		return b.declarationsList(ctx, cfg, req, rec)
	case proto.VerbDeclarationsReceipt:
		return b.declarationsReceipt(ctx, cfg, req, rec)
	case proto.VerbCertificatesRequest:
		return b.certificatesRequest(ctx, cfg, req, rec)
	case proto.VerbCertificatesDownload:
		return b.certificatesDownload(ctx, cfg, req, rec)
	}
	return nil, unknownVerb(req.Verb)
}

func (b *Broker) admin(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	switch req.Verb {
	case proto.VerbAdminCensusName:
		return b.censusName(ctx, cfg, req, rec)
	case proto.VerbStatus:
		return b.status(cfg, req, rec.Caller)
	case proto.VerbAdminSelftest:
		return b.selftest(ctx, cfg, req)
	case proto.VerbAdminPending:
		if perr := noArgs(req); perr != nil {
			return nil, perr
		}
		return b.enrollments.list(b.opts.Clock()), nil
	case proto.VerbAdminApprove:
		return b.approve(req, rec)
	case proto.VerbAdminReload:
		if perr := noArgs(req); perr != nil {
			return nil, perr
		}
		if err := b.Reload(); err != nil {
			return nil, proto.Errorf(proto.CodeInvalidArgument, "the configuration was not reloaded: %v", err)
		}
		return proto.ReloadResult{Reloaded: true}, nil
	}
	return nil, unknownVerb(req.Verb)
}

func unknownVerb(verb string) *proto.Error {
	if len(verb) > maxAuditVerb {
		verb = verb[:maxAuditVerb]
	}
	return proto.Errorf(proto.CodeInvalidArgument, "unknown verb %q", verb)
}

// peerName names a peer before the caller list is checked.
func (b *Broker) peerName(p peer) string {
	if p.kind == kindNetwork {
		return p.key
	}
	return userName(p.uid)
}

func userName(uid uint32) string {
	id := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(id); err == nil {
		return u.Username
	}
	return "uid " + id
}

func asProtoError(err error) *proto.Error {
	var perr *proto.Error
	if errors.As(err, &perr) {
		return perr
	}
	return proto.Errorf(proto.CodeInvalidArgument, "%v", err)
}
