package broker

import (
	"bytes"
	"context"
	"errors"
	"log"
	"math"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// signingVerbs sign with the certificate: on a human broker each needs the
// password of the call, or one the caller asked the broker to keep.
var signingVerbs = map[string]bool{
	proto.VerbList:                 true,
	proto.VerbShow:                 true,
	proto.VerbDownload:             true,
	proto.VerbComparecer:           true,
	proto.VerbNIFCheck:             true,
	proto.VerbDeclarationsList:     true,
	proto.VerbDeclarationsReceipt:  true,
	proto.VerbCertificatesRequest:  true,
	proto.VerbCertificatesDownload: true,
	proto.VerbAdminSelftest:        true,
	proto.VerbAdminCensusName:      true,
}

// kept holds the key auth values that callers asked a human broker to
// keep, one per caller, in memory only.
type kept struct {
	mu   sync.Mutex
	auth map[string]keptAuth
}

type keptAuth struct {
	auth  []byte
	until time.Time
}

func newKept() *kept { return &kept{auth: map[string]keptAuth{}} }

// get is a copy of the auth value kept for caller, or nil. A copy: lock
// clears the kept one, maybe while a call still signs with it.
func (k *kept) get(caller string, now time.Time) []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	a, ok := k.auth[caller]
	if !ok {
		return nil
	}
	if !now.Before(a.until) {
		k.drop(caller)
		return nil
	}
	return bytes.Clone(a.auth)
}

func (k *kept) keep(caller string, auth []byte, until time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.drop(caller)
	k.auth[caller] = keptAuth{auth: bytes.Clone(auth), until: until}
}

// forget drops the auth value of caller and tells whether there was one
// still valid.
func (k *kept) forget(caller string, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	a, ok := k.auth[caller]
	k.drop(caller)
	return ok && now.Before(a.until)
}

func (k *kept) drop(caller string) {
	if a, ok := k.auth[caller]; ok {
		clear(a.auth)
		delete(k.auth, caller)
	}
}

const (
	// authFailLimit is how many wrong passwords a caller may try before
	// the broker backs off, well below the TPM dictionary attack limit.
	authFailLimit   = 3
	authBackoffBase = 30 * time.Second
	authBackoffMax  = 15 * time.Minute
	// tpmLockoutReserve leaves at least one TPM try unused (when MaxTries > 1)
	// so allowed callers cannot drive the TPM into hardware lockout.
	tpmLockoutReserve = 1
)

type authThrottle struct {
	mu      sync.Mutex
	callers map[string]authState
}

type authState struct {
	failures     int
	lastFailure  time.Time
	blockedUntil time.Time
}

func newAuthThrottle() *authThrottle {
	return &authThrottle{callers: map[string]authState{}}
}

func (t *authThrottle) check(caller string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.callers[caller]
	if !ok || !now.Before(st.blockedUntil) {
		return 0
	}
	return st.blockedUntil.Sub(now)
}

func (t *authThrottle) recordFailure(caller string, now time.Time, recovery time.Duration, nearReserve bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	maxWait := max(authBackoffMax, recovery)
	st := t.callers[caller]
	if !st.lastFailure.IsZero() && now.After(st.lastFailure) {
		if forgiven := int(now.Sub(st.lastFailure) / maxWait); forgiven > 0 {
			st.failures = max(0, st.failures-forgiven)
		}
	}
	st.failures++
	st.lastFailure = now
	var wait time.Duration
	switch {
	case st.failures >= authFailLimit && nearReserve:
		wait = maxWait
	case st.failures == authFailLimit:
		wait = min(authBackoffBase, maxWait)
	case st.failures == authFailLimit+1:
		wait = min(4*authBackoffBase, maxWait)
	case st.failures == authFailLimit+2:
		wait = min(authBackoffMax, maxWait)
	case st.failures > authFailLimit+2:
		wait = maxWait
	}
	if wait > 0 {
		st.blockedUntil = now.Add(wait)
	}
	t.callers[caller] = st
}

func (t *authThrottle) reset(caller string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.callers, caller)
}

// authorize gives ctx the key auth value of one call of a human broker.
// It signs once with the key first, so that a wrong password stops here
// and nothing reaches the AEAT. caller names the caller for a kept
// password and wrong-password backoff.
func (b *Broker) authorize(ctx context.Context, cfg *config.Config, caller string, req proto.Request) (context.Context, *proto.Error) {
	if cfg.Key.Approval != config.ApprovalHuman || !signingVerbs[req.Verb] {
		return ctx, nil
	}
	key, perr := b.humanKey()
	if perr != nil {
		return ctx, perr
	}
	return b.authorizeKey(ctx, key, caller, req)
}

func (b *Broker) authorizeKey(ctx context.Context, key humanKey, caller string, req proto.Request) (context.Context, *proto.Error) {
	now := b.opts.Clock()
	a := req.Approval
	if a == nil {
		auth := b.kept.get(caller, now)
		if auth == nil {
			return ctx, proto.Errorf(proto.CodeApprovalRequired, "this broker needs the password of the certificate for each use")
		}
		return key.withAuth(ctx, auth), nil
	}
	if a.RememberSeconds < 0 || a.RememberSeconds > proto.MaxRememberSeconds {
		return ctx, proto.Errorf(proto.CodeInvalidArgument, "remember_seconds must be from 0 to %d", proto.MaxRememberSeconds)
	}
	if wait := b.authThrottle.check(caller, now); wait > 0 {
		e := proto.Errorf(proto.CodeRateLimited, "too many wrong passwords; wait before trying again")
		e.RetryAfterSeconds = max(1, int(math.Ceil(wait.Seconds())))
		return ctx, e
	}
	auth := key.authFrom([]byte(a.Password))
	b.authCheckMu.Lock()
	if wait := b.authThrottle.check(caller, b.opts.Clock()); wait > 0 {
		b.authCheckMu.Unlock()
		clear(auth)
		e := proto.Errorf(proto.CodeRateLimited, "too many wrong passwords; wait before trying again")
		e.RetryAfterSeconds = max(1, int(math.Ceil(wait.Seconds())))
		return ctx, e
	}
	res := key.check(auth)
	if res.err != nil {
		if res.err.Code == proto.CodeApprovalWrong {
			b.authThrottle.recordFailure(caller, b.opts.Clock(), res.recovery, res.nearReserve)
		}
		b.authCheckMu.Unlock()
		clear(auth)
		return ctx, res.err
	}
	b.authThrottle.reset(caller)
	b.authCheckMu.Unlock()
	if a.RememberSeconds > 0 {
		b.kept.keep(caller, auth, now.Add(time.Duration(a.RememberSeconds)*time.Second))
	}
	return key.withAuth(ctx, auth), nil
}

type checkResult struct {
	err         *proto.Error
	recovery    time.Duration // floor for capped backoff and failure decay
	nearReserve bool          // one more failure would reach the TPM reserve
}

// humanKey is the key of a human broker: it turns the typed password into
// the auth value of the key, checks it, and hands it to one call.
type humanKey interface {
	authFrom(password []byte) []byte
	check(auth []byte) checkResult
	withAuth(ctx context.Context, auth []byte) context.Context
}

func (b *Broker) humanKey() (humanKey, *proto.Error) {
	switch s := b.identity.Signer.(type) {
	case *tpmkey.Signer:
		return tpmHuman{s: s, log: b.log}, nil
	case *keychain.Signer:
		return keychainHuman{s: s, log: b.log}, nil
	}
	return nil, proto.Errorf(proto.CodeInternal, "the key of this broker is neither in a TPM nor in a keychain")
}

type tpmHuman struct {
	s   *tpmkey.Signer
	log *log.Logger
}

func (tpmHuman) authFrom(password []byte) []byte { return tpmkey.AuthFromPassword(password) }

func (tpmHuman) withAuth(ctx context.Context, auth []byte) context.Context {
	return tpmkey.WithAuth(ctx, auth)
}

func (h tpmHuman) check(auth []byte) checkResult {
	l, lerr := h.s.Lockout()
	if lerr != nil {
		h.log.Printf("tpm: %v", lerr)
		return checkResult{err: keyError(proto.DetailTPM, proto.CodeInternal, "the TPM lockout state could not be read"), recovery: authBackoffMax}
	}
	rec := max(authBackoffMax, l.Interval)
	reserve := uint32(0)
	if l.MaxTries > 1 {
		reserve = min(tpmLockoutReserve, l.MaxTries-1)
	}
	if l.MaxTries > 0 && (l.Locked() || l.Failures+reserve >= l.MaxTries) {
		e := proto.Errorf(proto.CodeTPMLockedOut, "the TPM has too few password tries left; wait before trying again")
		if l.Interval > 0 {
			e.RetryAfterSeconds = int(math.Ceil(l.Interval.Seconds()))
		}
		return checkResult{err: e, recovery: rec, nearReserve: true}
	}
	err := h.s.WithAuth(auth).Check()
	var locked *tpmkey.LockedOutError
	switch {
	case err == nil:
		return checkResult{recovery: rec}
	case errors.Is(err, tpmkey.ErrWrongAuth):
		near := l.MaxTries > 1 && l.Failures+1+reserve+1 >= l.MaxTries
		return checkResult{err: keyError(proto.DetailTPM, proto.CodeApprovalWrong, "the TPM refused the password"), recovery: rec, nearReserve: near}
	case errors.As(err, &locked):
		e := proto.Errorf(proto.CodeTPMLockedOut, "the TPM refuses every password for a while, after too many wrong ones")
		if locked.Wait > 0 {
			e.RetryAfterSeconds = int(math.Ceil(locked.Wait.Seconds()))
		}
		return checkResult{err: e, recovery: rec, nearReserve: true}
	}
	h.log.Printf("tpm: %v", err)
	return checkResult{err: keyError(proto.DetailTPM, proto.CodeInternal, "the TPM did not sign"), recovery: rec}
}

// keyError is an error of the key of this broker. The detail says where
// the key is, so that the CLI can name it.
func keyError(where, code, message string) *proto.Error {
	e := proto.Errorf(code, "%s", message)
	e.Detail = where
	return e
}

type keychainHuman struct {
	s   *keychain.Signer
	log *log.Logger
}

func (h keychainHuman) authFrom(password []byte) []byte { return h.s.AuthFromPassword(password) }

func (h keychainHuman) withAuth(ctx context.Context, auth []byte) context.Context {
	return h.s.WithAuth(ctx, auth)
}

func (h keychainHuman) check(auth []byte) checkResult {
	err := h.s.CheckAuth(auth)
	switch {
	case err == nil:
		return checkResult{recovery: authBackoffMax}
	case errors.Is(err, keychain.ErrWrongPassword):
		return checkResult{err: keyError(proto.DetailKeychain, proto.CodeApprovalWrong, "the keychain refused the password"), recovery: authBackoffMax}
	case errors.Is(err, keychain.ErrNotAuthorized):
		return checkResult{err: keyError(proto.DetailKeychain, proto.CodeInternal, "this aeat binary is not authorized in the keychain"), recovery: authBackoffMax}
	}
	h.log.Printf("keychain: %v", err)
	return checkResult{err: keyError(proto.DetailKeychain, proto.CodeInternal, "the keychain did not sign"), recovery: authBackoffMax}
}

// approvalOf is the approval model of cfg, as status gives it.
func approvalOf(cfg *config.Config) string {
	if cfg.Key.Approval == config.ApprovalHuman {
		return proto.ApprovalHuman
	}
	return proto.ApprovalAgent
}
