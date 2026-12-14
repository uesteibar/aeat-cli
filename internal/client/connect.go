package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

// DefaultPoll is how often aeat connect asks whether the request was
// approved.
const DefaultPoll = 3 * time.Second

// ConnectOptions of Connect.
type ConnectOptions struct {
	Dir     string // the configuration directory of the user
	Address string // HOST or HOST:PORT, as the user typed it
	Host    string // this machine, for the administrator
	User    string // this user, for the administrator
	Wait    bool   // wait for the approval, up to the expiry of the request
	Poll    time.Duration
	OnCode  func(ConnectStatus) // with Wait: called once, when the code is known
	Now     func() time.Time
}

// ConnectStatus is the outcome of Connect, and the result of
// aeat connect --json.
type ConnectStatus struct {
	State             string `json:"state"` // proto.EnrollPending or proto.EnrollApproved
	Address           string `json:"address"`
	Code              string `json:"code,omitempty"`     // the request code this side computed
	Fingerprint       string `json:"broker_fingerprint"` // the key the broker showed
	CallerFingerprint string `json:"caller_fingerprint"`
	KeyCreated        bool   `json:"key_created"`
	DirModeWas        string `json:"dir_mode_was,omitempty"` // the mode of the configuration folder before this run made it 0700
	Name              string `json:"name,omitempty"`         // approved: the caller name on the broker
	ExpiresAt         string `json:"expires_at,omitempty"`   // pending: RFC 3339
}

// Connect enrolls the caller key of the user with a remote broker. The
// first contact pins the key of the broker in connect.toml; an approval
// moves the pin to broker.toml. A broker that shows another key than the
// pinned one is refused.
func Connect(ctx context.Context, o ConnectOptions) (ConnectStatus, *proto.Error) {
	if !config.ValidNamePart(o.Host) || !config.ValidNamePart(o.User) {
		return ConnectStatus{}, proto.Errorf(proto.CodeInvalidArgument,
			"host %q and user %q must be 1 to 64 letters, digits, dots, dashes or underscores", o.Host, o.User)
	}
	addr, perr := NormalizeAddress(o.Address)
	if perr != nil {
		return ConnectStatus{}, perr
	}
	if o.Dir == "" {
		return ConnectStatus{}, proto.Errorf(proto.CodeNotSetUp, "no configuration directory: set HOME or %s", EnvConfigDir)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = DefaultPoll
	}
	pin, pinFile, saved, perr := pinFor(o.Dir, addr)
	if perr != nil {
		return ConnectStatus{}, perr
	}
	dirWas, perr := privateDir(o.Dir)
	if perr != nil {
		return ConnectStatus{}, perr
	}
	key, created, perr := callerKey(o.Dir, o.Host+"/"+o.User, o.Now())
	if perr != nil {
		return ConnectStatus{DirModeWas: dirWas}, perr
	}
	callerFP := proto.Fingerprint(key.Leaf)
	s := ConnectStatus{Address: addr, KeyCreated: created, CallerFingerprint: proto.FormatFingerprint(callerFP), DirModeWas: dirWas}

	e := enrollment{addr: addr, key: key, pin: pin, args: proto.EnrollArgs{Host: o.Host, User: o.User}}
	var res proto.EnrollResult
	var seen []byte
	started := true
	if saved != "" {
		// Ask about the request this user made before, and keep its code.
		res, seen, perr = e.request(ctx)
		started = perr != nil && perr.Code == proto.CodeNotFound
		s.Code = saved
	}
	if started {
		res, seen, s.Code, perr = e.start(ctx, callerFP)
	}
	if perr != nil {
		if perr.Code == proto.CodeBrokerUntrusted {
			perr.Message += "; if the broker was set up again, delete " + pinFile + " and connect again"
		}
		return s, perr
	}
	s.Fingerprint = proto.FormatFingerprint(seen)
	if pin == nil && res.State == proto.EnrollApproved {
		// Nobody compared a code for this broker key yet: an approval
		// without a pin could come from a machine in the middle.
		return s, proto.Errorf(proto.CodeBrokerUntrusted,
			"the broker at %s says this key is already approved, but this user never pinned its key; ask the administrator to remove the caller, then connect again", addr)
	}
	e.pin = seen
	if started && res.State == proto.EnrollPending {
		if err := writeTOML(o.Dir, ConnectFile, connectFile{Address: addr, Fingerprint: s.Fingerprint, Code: s.Code}); err != nil {
			return s, proto.Errorf(proto.CodeInternal, "save %s: %v", ConnectFile, err)
		}
	}
	if res.State == proto.EnrollPending {
		s.State, s.ExpiresAt = proto.EnrollPending, res.ExpiresAt
		if !o.Wait {
			return s, nil
		}
		if o.OnCode != nil {
			o.OnCode(s)
		}
		if res, perr = e.wait(ctx, res, o.Poll, o.Now); perr != nil {
			return s, perr
		}
	}
	if res.State != proto.EnrollApproved {
		return s, proto.Errorf(proto.CodeInternal, "the broker answered the state %q", res.State)
	}
	s.State, s.Name, s.ExpiresAt = proto.EnrollApproved, res.Name, ""
	if err := writeTOML(o.Dir, BrokerFile, brokerFile{Address: addr, Fingerprint: s.Fingerprint, Name: res.Name}); err != nil {
		return s, proto.Errorf(proto.CodeInternal, "save %s: %v", BrokerFile, err)
	}
	if err := os.Remove(filepath.Join(o.Dir, ConnectFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return s, proto.Errorf(proto.CodeInternal, "remove %s: %v", ConnectFile, err)
	}
	return s, nil
}

// pinFor returns the pinned key of the broker at addr, the file that holds
// it, and the code of the request that waits for that key, if any.
// broker.toml for another broker is an error: connect never replaces it.
func pinFor(dir, addr string) (pin []byte, file, code string, perr *proto.Error) {
	c, found, perr := readConnectFile(dir)
	if perr != nil {
		return nil, "", "", perr
	}
	if found && c.Address == addr {
		pin, _ = proto.ParseFingerprint(c.Fingerprint)
		file, code = filepath.Join(dir, ConnectFile), c.Code
	}
	t, found, perr := readBrokerFile(dir)
	if perr != nil {
		return nil, "", "", perr
	}
	if !found {
		return pin, file, code, nil
	}
	path := filepath.Join(dir, BrokerFile)
	if t.Socket != "" || t.Address != addr {
		where := t.Socket + t.Address
		return nil, "", "", proto.Errorf(proto.CodeInvalidArgument,
			"this user already uses the broker at %s (%s); delete that file first to connect to another one", where, path)
	}
	fp, _ := proto.ParseFingerprint(t.Fingerprint)
	if !bytes.Equal(fp, pin) {
		code = ""
	}
	return fp, path, code, nil
}

// privateDir creates the configuration folder, or makes it 0700 when its
// group or others may use it. was is the mode it had, when it changed.
func privateDir(dir string) (was string, perr *proto.Error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", proto.Errorf(proto.CodeInternal, "create %s: %v", dir, err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", proto.Errorf(proto.CodeInternal, "read %s: %v", dir, err)
	}
	if info.Mode().Perm()&^dirMode == 0 {
		return "", nil
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return "", proto.Errorf(proto.CodeInternal, "make %s private: %v", dir, err)
	}
	return fmt.Sprintf("%04o", info.Mode().Perm()), nil
}

// callerKey loads the caller key of the user, or creates it when there is
// none. created reports a new key. The folder exists: see privateDir.
func callerKey(dir, name string, now time.Time) (key tls.Certificate, created bool, perr *proto.Error) {
	key, perr = loadCallerKey(dir)
	path := filepath.Join(dir, CallerKeyFile)
	if _, err := os.Lstat(path); perr == nil || !errors.Is(err, fs.ErrNotExist) {
		return key, false, perr
	}
	data, err := selfsigned.Generate("aeat caller "+name, now)
	if err != nil {
		return key, false, proto.Errorf(proto.CodeInternal, "create the caller key: %v", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if errors.Is(err, fs.ErrExist) { // another aeat connect was quicker
		key, perr = loadCallerKey(dir)
		return key, false, perr
	}
	if err != nil {
		return key, false, proto.Errorf(proto.CodeInternal, "create %s: %v", path, err)
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return key, false, proto.Errorf(proto.CodeInternal, "write %s: %v", path, err)
	}
	key, perr = loadCallerKey(dir)
	return key, perr == nil, perr
}

// enrollment talks to one broker about the request of the caller key.
type enrollment struct {
	addr string
	key  tls.Certificate
	pin  []byte
	args proto.EnrollArgs
}

// send makes one call, to the pinned key when there is a pin, and returns
// the key the broker showed.
func (e enrollment) send(ctx context.Context, verb string, args, result any) ([]byte, *proto.Error) {
	c, seen, perr := dialRemote(ctx, e.addr, e.key, e.pin)
	if perr != nil {
		return seen, perr
	}
	req, err := proto.NewRequest(verb, args)
	if err != nil {
		c.Close()
		return seen, proto.Errorf(proto.CodeInternal, "encode the request: %v", err)
	}
	_, perr = exchange(ctx, c, req, result)
	return seen, perr
}

// request asks about the request of the key, without making a new one.
func (e enrollment) request(ctx context.Context) (proto.EnrollResult, []byte, *proto.Error) {
	var res proto.EnrollResult
	seen, perr := e.send(ctx, proto.VerbEnroll, e.args, &res)
	return res, seen, perr
}

// start makes a new request and returns its code. It commits to a fresh
// nonce, and reveals the nonce only once the broker answered with its own
// nonce, and only to the same broker key. An approved key gets no code.
func (e enrollment) start(ctx context.Context, callerFP []byte) (proto.EnrollResult, []byte, string, *proto.Error) {
	nonce := proto.NewNonce()
	args := e.args
	args.Commitment = proto.EncodeNonce(proto.Commitment(nonce))
	var res proto.EnrollResult
	seen, perr := e.send(ctx, proto.VerbEnroll, args, &res)
	if perr != nil || res.State != proto.EnrollPending {
		return res, seen, "", perr
	}
	brokerNonce, ok := proto.ParseNonce(res.BrokerNonce)
	if !ok {
		return res, seen, "", proto.Errorf(proto.CodeInternal, "the broker sent the nonce %q", res.BrokerNonce)
	}
	e.pin = seen
	var revealed proto.EnrollResult
	if _, perr := e.send(ctx, proto.VerbReveal, proto.RevealArgs{Nonce: proto.EncodeNonce(nonce)}, &revealed); perr != nil {
		return res, seen, "", perr
	}
	return revealed, seen, proto.EnrollmentCode(callerFP, seen, nonce, brokerNonce), nil
}

// wait asks again every poll until the request is approved or expires.
func (e enrollment) wait(ctx context.Context, res proto.EnrollResult, poll time.Duration, now func() time.Time) (proto.EnrollResult, *proto.Error) {
	expires, err := time.Parse(time.RFC3339, res.ExpiresAt)
	if err != nil {
		return res, proto.Errorf(proto.CodeInternal, "the broker sent the expiry %q", res.ExpiresAt)
	}
	pause := poll
	for res.State == proto.EnrollPending {
		if !now().Before(expires) {
			return res, proto.Errorf(proto.CodeNotFound, "the request expired; run aeat connect again")
		}
		t := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			t.Stop()
			return res, proto.Errorf(proto.CodeInternal, "interrupted")
		case <-t.C:
		}
		next, _, perr := e.request(ctx)
		switch {
		case perr == nil:
			res, pause = next, poll
		case perr.Code == proto.CodeRateLimited:
			pause = max(poll, time.Duration(perr.RetryAfterSeconds)*time.Second)
		default:
			return res, perr
		}
	}
	return res, nil
}
