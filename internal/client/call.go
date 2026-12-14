package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

// CallTimeout bounds a call without a deadline of its own. The broker
// bounds each AEAT call far below it.
const CallTimeout = 5 * time.Minute

const (
	dialTimeout = 10 * time.Second
	maxKeyBytes = 64 << 10
)

// conn is a connection the client can half-close: the broker reads the
// request up to the end of the stream.
type conn interface {
	net.Conn
	CloseWrite() error
}

// Do sends one request and decodes the result into result, when result is
// not nil. The response is returned also on a refusal: it carries the
// warnings.
func (t Target) Do(ctx context.Context, verb string, args, result any) (proto.Response, *proto.Error) {
	return t.DoApproved(ctx, verb, args, nil, result)
}

// DoApproved is Do with the password of a broker that asks for one at
// each use. a may be nil.
func (t Target) DoApproved(ctx context.Context, verb string, args any, a *proto.Approval, result any) (proto.Response, *proto.Error) {
	req, err := proto.NewRequest(verb, args)
	if err != nil {
		return proto.Response{}, proto.Errorf(proto.CodeInternal, "encode the request: %v", err)
	}
	req.Approval = a
	var c conn
	var perr *proto.Error
	switch {
	case t.Socket != "":
		c, perr = dialUnix(ctx, t.Socket, t.System, t.Session)
	case t.Address != "":
		pin, ok := proto.ParseFingerprint(t.Fingerprint)
		if !ok {
			return proto.Response{}, proto.Errorf(proto.CodeNotSetUp, "no pinned key for the broker at %s", t.Address)
		}
		var key tls.Certificate
		if key, perr = loadCallerKey(t.Dir); perr == nil {
			c, _, perr = dialRemote(ctx, t.Address, key, pin)
		}
	default:
		perr = noBroker("no broker is set up")
	}
	if perr != nil {
		return proto.Response{}, perr
	}
	return exchange(ctx, c, req, result)
}

func exchange(ctx context.Context, c conn, req proto.Request, result any) (proto.Response, *proto.Error) {
	defer c.Close()
	deadline := time.Now().Add(CallTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	if err := proto.WriteRequest(c, req); err != nil {
		return proto.Response{}, callError(ctx, "send the request", err)
	}
	if err := c.CloseWrite(); err != nil {
		return proto.Response{}, callError(ctx, "send the request", err)
	}
	resp, err := proto.ReadResponse(c, proto.MaxResponseBytes)
	if err != nil {
		var perr *proto.Error
		if ctx.Err() == nil && errors.As(err, &perr) && perr.Code == proto.CodeUnsupportedVersion {
			return resp, perr
		}
		return proto.Response{}, callError(ctx, "read the answer", err)
	}
	if !resp.OK {
		return resp, resp.Error
	}
	if result != nil {
		dec := json.NewDecoder(bytes.NewReader(resp.Result))
		dec.DisallowUnknownFields()
		if err := dec.Decode(result); err != nil {
			return resp, proto.Errorf(proto.CodeInternal, "the answer of the broker does not match this version of aeat: %v", err)
		}
	}
	return resp, nil
}

func callError(ctx context.Context, what string, err error) *proto.Error {
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return proto.Errorf(proto.CodeInternal, "interrupted")
	case ctx.Err() != nil || errors.As(err, &ne) && ne.Timeout():
		return proto.Errorf(proto.CodeBrokerDown, "the broker did not answer in time")
	}
	return proto.Errorf(proto.CodeBrokerDown, "%s: %v", what, err)
}

func dialUnix(ctx context.Context, path string, system bool, session *Session) (conn, *proto.Error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	switch {
	case err == nil:
		return c.(*net.UnixConn), nil
	case errors.Is(err, fs.ErrNotExist) && system:
		return nil, noBroker("no broker is set up: no %s", path)
	case errors.Is(err, fs.ErrNotExist):
		return nil, proto.Errorf(proto.CodeBrokerDown, "no broker listens on %s", path)
	case errors.Is(err, fs.ErrPermission):
		if me, ok := session.lacksGroup(path); ok {
			return nil, &proto.Error{Code: proto.CodeSessionNeedsGroup, Caller: me,
				Message: "the session of " + me + " does not have the group of the broker socket " + path + " yet"}
		}
		me := currentUser()
		return nil, &proto.Error{Code: proto.CodeNotCaller, Caller: me, Message: "user " + me + " may not use the broker socket " + path}
	case errors.Is(err, syscall.ECONNREFUSED):
		return nil, proto.Errorf(proto.CodeBrokerDown, "the broker at %s does not answer", path)
	}
	return nil, proto.Errorf(proto.CodeBrokerDown, "connect to %s: %v", path, err)
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return strconv.Itoa(os.Getuid())
}

// dialRemote opens mutual TLS with key. With pin, the broker must show the
// key of that fingerprint; without, any key is accepted and returned, for
// the first contact of an enrollment.
func dialRemote(ctx context.Context, address string, key tls.Certificate, pin []byte) (conn, []byte, *proto.Error) {
	var seen []byte
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{key},
		// The broker key is self-signed: it is checked by its fingerprint
		// below, against the pin of the user.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the broker sent no certificate")
			}
			seen = proto.Fingerprint(cs.PeerCertificates[0])
			if pin != nil && !bytes.Equal(seen, pin) {
				return errors.New("the broker key does not match the pinned key")
			}
			return nil
		},
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: dialTimeout}, Config: cfg}
	c, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		if pin != nil && seen != nil && !bytes.Equal(seen, pin) {
			return nil, seen, &proto.Error{
				Code: proto.CodeBrokerUntrusted,
				Message: "the broker at " + address + " shows the key " + proto.FormatFingerprint(seen) +
					", not the pinned key " + proto.FormatFingerprint(pin),
			}
		}
		return nil, seen, proto.Errorf(proto.CodeBrokerDown, "cannot reach the broker at %s: %v", address, err)
	}
	return c.(*tls.Conn), seen, nil
}

// loadCallerKey reads the caller key of the user. Like ssh, it refuses a
// key that other users can read.
func loadCallerKey(dir string) (tls.Certificate, *proto.Error) {
	path := filepath.Join(dir, CallerKeyFile)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "no caller key at %s: run aeat connect", path)
	}
	if err != nil {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "read the caller key: %v", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "read the caller key: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "other users can read the caller key %s: run chmod 600 %s", path, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxKeyBytes))
	if err != nil {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "read the caller key %s: %v", path, err)
	}
	key, err := selfsigned.Load(data)
	if err != nil {
		return tls.Certificate{}, proto.Errorf(proto.CodeNotSetUp, "the caller key %s: %v", path, err)
	}
	return key, nil
}
