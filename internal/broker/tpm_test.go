package broker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
	"github.com/google/go-tpm/tpm2/transport/simulator"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// The simulator is one per process.
var (
	simOnce sync.Once
	simTPM  transport.TPMCloser
	simErr  error
)

type noClose struct{ transport.TPM }

func (noClose) Close() error { return nil }

func simOpener(t *testing.T) tpmkey.Opener {
	t.Helper()
	simOnce.Do(func() { simTPM, simErr = simulator.OpenSimulator() })
	if simErr != nil {
		t.Fatal(simErr)
	}
	return func() (transport.TPMCloser, error) { return noClose{simTPM}, nil }
}

// tpmSetup is a broker whose key is in the simulator.
type tpmSetup struct {
	approval string // config.ApprovalAgent (default) or config.ApprovalHuman
	password string // the password of a human broker
	auth     []byte // set by keyFile
}

// keyFile imports the key of c and gives the key file of the broker.
func (s *tpmSetup) keyFile(t *testing.T, c *testpki.Client) []byte {
	t.Helper()
	if s.approval == config.ApprovalHuman {
		s.auth = tpmkey.AuthFromPassword([]byte(s.password))
	} else {
		var err error
		if s.auth, err = tpmkey.RandomAuth(); err != nil {
			t.Fatal(err)
		}
	}
	open := simOpener(t)
	tpm, err := open()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := tpmkey.Import(tpm, c.Key, s.auth)
	if err != nil {
		t.Fatal(err)
	}
	data, err := tpmkey.EncodeFile(c.Chain(), blob)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// toml is the [key] table. An agent broker gets its auth value from a file
// in dev, from the credential otherwise.
func (s *tpmSetup) toml(t *testing.T, dir, credentials string, credential bool) string {
	t.Helper()
	if s.approval == config.ApprovalHuman {
		return fmt.Sprintf("\n[key]\nstorage = %q\napproval = %q\n", config.KeyStorageTPM, config.ApprovalHuman)
	}
	path := filepath.Join(dir, "key-auth")
	if credential {
		path = filepath.Join(credentials, KeyAuthCredential)
	}
	if err := os.WriteFile(path, s.auth, 0o600); err != nil {
		t.Fatal(err)
	}
	if credential {
		return fmt.Sprintf("\n[key]\nstorage = %q\n", config.KeyStorageTPM)
	}
	return fmt.Sprintf("\n[key]\nstorage = %q\nauth_file = %q\n", config.KeyStorageTPM, path)
}

const testPassword = "correct horse battery staple"

// callWith sends one request on the caller socket with an approval.
func (h *harness) callWith(verb string, args any, a *proto.Approval) proto.Response {
	h.t.Helper()
	req, err := proto.NewRequest(verb, args)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Approval = a
	raw, err := json.Marshal(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return roundTrip(h.t, dialUnix(h.t, h.socket), raw)
}

func humanBroker(t *testing.T) *harness {
	t.Helper()
	return start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword}})
}

// A human broker signs only with the password of the call, and nothing
// reaches the AEAT without the right one.
func TestHumanBrokerSignsOnlyWithThePasswordOfTheCall(t *testing.T) {
	h := humanBroker(t)
	t.Cleanup(func() { resetDA(t) })

	wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeApprovalRequired)
	refused := wantError(t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "not the password at all"}), proto.CodeApprovalWrong)
	if refused.Detail != proto.DetailTPM {
		t.Errorf("detail %q, want %q", refused.Detail, proto.DetailTPM)
	}
	if n := len(h.fake.Calls()); n != 0 {
		t.Fatalf("%d calls reached the AEAT without the password", n)
	}
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword}))
	if len(h.fake.Calls()) == 0 {
		t.Fatal("no call reached the fake AEAT with the password")
	}
	wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeApprovalRequired)

	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	if st.Approval != proto.ApprovalHuman {
		t.Fatalf("status approval = %q, want %q", st.Approval, proto.ApprovalHuman)
	}
	decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
}

// --remember keeps the password for the caller until it runs out or the
// caller locks the broker.
func TestHumanBrokerRemembersThePasswordUntilLock(t *testing.T) {
	clock := &testClock{}
	h := start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword}, clock: clock})

	if r := h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword, RememberSeconds: proto.MaxRememberSeconds + 1}); r.OK {
		t.Fatal("a broker kept a password longer than the most")
	}
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword, RememberSeconds: 60}))
	decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))

	if got := decode[proto.LockResult](t, h.call(proto.VerbLock, nil)); !got.Forgotten {
		t.Fatalf("lock = %+v, want forgotten", got)
	}
	wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeApprovalRequired)
	if got := decode[proto.LockResult](t, h.call(proto.VerbLock, nil)); got.Forgotten {
		t.Fatalf("second lock = %+v, want nothing forgotten", got)
	}

	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword, RememberSeconds: 60}))
	clock.advance(61 * time.Second)
	wantError(t, h.call(proto.VerbList, proto.ListArgs{}), proto.CodeApprovalRequired)
}

// The TPM locks after too many wrong passwords; the caller learns how
// long to wait, and nothing reaches the AEAT.
func TestHumanBrokerReportsTheLockout(t *testing.T) {
	h := humanBroker(t)
	setDA(t, 1)
	wantError(t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "not the password at all"}), proto.CodeApprovalWrong)
	e := wantError(t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword}), proto.CodeTPMLockedOut)
	if e.RetryAfterSeconds <= 0 {
		t.Fatalf("lockout without a wait: %+v", e)
	}
	if n := len(h.fake.Calls()); n != 0 {
		t.Fatalf("%d calls reached the AEAT", n)
	}
}

// Adapted from the audit lockout reproduction: an allowed caller trying
// wrong passwords cannot drive the TPM into hardware lockout.
func TestCallerCannotDriveTPMIntoLockout(t *testing.T) {
	clock := &testClock{}
	h := start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword}, clock: clock})
	t.Cleanup(func() { resetDA(t) })
	setDA(t, 10)

	wrong, throttled := 0, 0
	for i := 0; i < 25; i++ {
		r := h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "a wrong guess"})
		if r.OK {
			t.Fatal("wrong password accepted")
		}
		switch r.Error.Code {
		case proto.CodeApprovalWrong:
			wrong++
		case proto.CodeRateLimited:
			throttled++
			if r.Error.RetryAfterSeconds <= 0 {
				t.Fatalf("throttled without retry_after_seconds: %+v", r.Error)
			}
		case proto.CodeTPMLockedOut:
			t.Fatalf("call %d drove the TPM into lockout", i+1)
		default:
			t.Fatalf("call %d unexpected error: %+v", i+1, r.Error)
		}
	}
	if wrong != authFailLimit || throttled == 0 {
		t.Fatalf("wrong=%d throttled=%d, want wrong=%d and throttled>0", wrong, throttled, authFailLimit)
	}
	// The TPM itself is NOT locked out.
	l, err := tpmkey.ReadLockout(simOpener(t))
	if err != nil {
		t.Fatal(err)
	}
	if l.Locked() || l.Failures >= l.MaxTries {
		t.Fatalf("TPM locked out: %+v", l)
	}
	// After backoff expires, the right password works and resets the counter.
	clock.advance(authBackoffBase + time.Second)
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword}))

	// Even if a caller waits out every backoff, the broker stops before the
	// TPM reaches hardware lockout (leaving tpmLockoutReserve tries unused).
	for i := 0; i < 20; i++ {
		clock.advance(authBackoffMax + time.Second)
		r := h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "another wrong guess"})
		if r.OK {
			t.Fatal("wrong password accepted")
		}
		if r.Error.Code == proto.CodeTPMLockedOut {
			break
		}
	}
	l, err = tpmkey.ReadLockout(simOpener(t))
	if err != nil {
		t.Fatal(err)
	}
	if l.Locked() || l.MaxTries-l.Failures < tpmLockoutReserve {
		t.Fatalf("TPM reached lockout or below reserve: %+v", l)
	}
}

// Adapted from review 31 (N2): with a vendor-like 2-hour TPM recovery period,
// a slow caller hits a backoff >= the recovery period well before the TPM
// reserve, and after waiting out the backoff the right password still works.
func TestSlowCallerHitsRecoveryBackoffBeforeReserve(t *testing.T) {
	const intervalSec = 7200 // 2h, typical TPM default
	clock := &testClock{}
	h := start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword}, clock: clock})
	t.Cleanup(func() { resetDA(t) })
	setDAInterval(t, 10, intervalSec)

	var maxRetry int
	for i := 0; i < 30; i++ {
		r := h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "wrong"})
		if r.OK {
			t.Fatal("wrong password accepted")
		}
		switch r.Error.Code {
		case proto.CodeApprovalWrong:
		case proto.CodeRateLimited:
			if r.Error.RetryAfterSeconds > maxRetry {
				maxRetry = r.Error.RetryAfterSeconds
			}
			d := time.Duration(r.Error.RetryAfterSeconds) * time.Second
			clock.advance(d)
			if maxRetry >= intervalSec {
				goto capped
			}
		case proto.CodeTPMLockedOut:
			t.Fatalf("reached TPM reserve before backoff reached recovery interval (maxRetry=%d)", maxRetry)
		default:
			t.Fatalf("unexpected error: %+v", r.Error)
		}
	}
	t.Fatalf("backoff never reached %ds (maxRetry=%d)", intervalSec, maxRetry)
capped:
	l, err := tpmkey.ReadLockout(simOpener(t))
	if err != nil {
		t.Fatal(err)
	}
	if l.Failures+tpmLockoutReserve >= l.MaxTries {
		t.Fatalf("TPM reached reserve before backoff capped: %+v", l)
	}
	// After the backoff, the right password still works.
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword}))
}

// simulatedTPMKey models a real TPM whose dictionary attack counter forgives
// one failure per Interval on the test clock (the software simulator uses wall
// time and cannot be fast-forwarded across hours).
type simulatedTPMKey struct {
	clock    *testClock
	password string
	maxTries uint32
	interval time.Duration
	failures uint32
	lastTick time.Time
	peak     uint32
}

func (k *simulatedTPMKey) advance() {
	now := k.clock.now()
	if k.failures == 0 || k.lastTick.IsZero() {
		k.lastTick = now
		return
	}
	if elapsed := now.Sub(k.lastTick); elapsed >= k.interval {
		forgiven := uint32(elapsed / k.interval)
		if forgiven >= k.failures {
			k.failures = 0
			k.lastTick = now
		} else {
			k.failures -= forgiven
			k.lastTick = k.lastTick.Add(time.Duration(forgiven) * k.interval)
		}
	}
}

func (k *simulatedTPMKey) authFrom(password []byte) []byte { return append([]byte(nil), password...) }
func (k *simulatedTPMKey) withAuth(ctx context.Context, _ []byte) context.Context {
	return ctx
}
func (k *simulatedTPMKey) check(auth []byte) checkResult {
	k.advance()
	rec := max(authBackoffMax, k.interval)
	reserve := uint32(0)
	if k.maxTries > 1 {
		reserve = min(tpmLockoutReserve, k.maxTries-1)
	}
	if k.maxTries > 0 && k.failures+reserve >= k.maxTries {
		e := proto.Errorf(proto.CodeTPMLockedOut, "the TPM has too few password tries left; wait before trying again")
		e.RetryAfterSeconds = int(math.Ceil(k.interval.Seconds()))
		return checkResult{err: e, recovery: rec, nearReserve: true}
	}
	if string(auth) == k.password {
		return checkResult{recovery: rec}
	}
	if k.failures == 0 {
		k.lastTick = k.clock.now()
	}
	k.failures++
	if k.failures > k.peak {
		k.peak = k.failures
	}
	near := k.maxTries > 1 && k.failures+reserve+1 >= k.maxTries
	return checkResult{
		err:         keyError(proto.DetailTPM, proto.CodeApprovalWrong, "the TPM refused the password"),
		recovery:    rec,
		nearReserve: near,
	}
}

// Adapted from review 31 (N2): a slow caller waiting out every backoff for
// 200 tries can never drive a TPM with a 2-hour recovery interval to its
// reserve, and after the backoff the right password still works.
func TestSlowCallerCannotDriveTPMToReserve(t *testing.T) {
	clock := &testClock{}
	key := &simulatedTPMKey{
		clock:    clock,
		password: testPassword,
		maxTries: 10,
		interval: 2 * time.Hour,
	}
	b := &Broker{
		opts:         Options{Clock: clock.now},
		kept:         newKept(),
		authThrottle: newAuthThrottle(),
	}

	var lastWait time.Duration
	for i := 0; i < 200; i++ {
		_, perr := b.authorizeKey(context.Background(), key, "uid=1000", proto.Request{Verb: proto.VerbList, Approval: &proto.Approval{Password: "wrong"}})
		if perr == nil {
			t.Fatal("wrong password accepted")
		}
		switch perr.Code {
		case proto.CodeApprovalWrong:
		case proto.CodeRateLimited:
			lastWait = time.Duration(perr.RetryAfterSeconds) * time.Second
			clock.advance(lastWait)
		case proto.CodeTPMLockedOut:
			t.Fatalf("iter %d reached TPM reserve (peak=%d, failures=%d)", i, key.peak, key.failures)
		default:
			t.Fatalf("unexpected error: %+v", perr)
		}
	}
	if key.peak+tpmLockoutReserve >= key.maxTries {
		t.Fatalf("peak TPM failures = %d reached reserve (maxTries=%d)", key.peak, key.maxTries)
	}
	clock.advance(max(lastWait, key.interval) + time.Second)
	if _, perr := b.authorizeKey(context.Background(), key, "uid=1000", proto.Request{Verb: proto.VerbList, Approval: &proto.Approval{Password: testPassword}}); perr != nil {
		t.Fatalf("right password refused after slow wrong tries: %+v", perr)
	}
}

// Adapted from review 31 (N2): per-caller wrong-password counts decay over
// time so a quiet period forgives earlier mistakes.
func TestAuthBackoffDecaysOverTime(t *testing.T) {
	clock := &testClock{}
	h := start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword}, clock: clock})
	t.Cleanup(func() { resetDA(t) })
	setDA(t, 10)

	for i := 0; i < authFailLimit; i++ {
		wantError(t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "wrong"}), proto.CodeApprovalWrong)
	}
	clock.advance(24 * time.Hour)
	wantError(t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "wrong"}), proto.CodeApprovalWrong)
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword}))
}

// A failed Lockout() read fails closed before consuming a TPM auth try.
func TestTPMLockoutReadFailureFailsClosed(t *testing.T) {
	c := sharedKit(t).Clients[fakeaeat.ClientRSA]
	auth := tpmkey.AuthFromPassword([]byte(testPassword))
	open := simOpener(t)
	tpm, err := open()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := tpmkey.Import(tpm, c.Key, auth)
	if err != nil {
		t.Fatal(err)
	}

	var failOpen atomic.Bool
	var opens atomic.Int32
	flakyOpen := func() (transport.TPMCloser, error) {
		opens.Add(1)
		if failOpen.Load() {
			return nil, errors.New("tpm unavailable")
		}
		return open()
	}
	signer, err := tpmkey.NewSigner(flakyOpen, blob, nil)
	if err != nil {
		t.Fatal(err)
	}
	opens.Store(0)
	failOpen.Store(true)

	h := tpmHuman{s: signer, log: log.New(io.Discard, "", 0)}
	res := h.check(auth)
	if res.err == nil || res.err.Code != proto.CodeInternal || res.err.Detail != proto.DetailTPM {
		t.Fatalf("check result = %+v, want internal tpm error", res.err)
	}
	if got := opens.Load(); got != 1 {
		t.Fatalf("open called %d times, want 1 (must fail closed on Lockout read without calling Check)", got)
	}
}

// The password never reaches the audit log, the log of the broker or the
// trace, nor the auth value that the TPM checks.
func TestThePasswordStaysOutOfLogsAndTrace(t *testing.T) {
	state := t.TempDir()
	h := start(t, setup{tpm: &tpmSetup{approval: config.ApprovalHuman, password: testPassword},
		trace: true, env: map[string]string{EnvState: state}})
	t.Cleanup(func() { resetDA(t) })
	h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: "a wrong password, twelve+"})
	decode[proto.ListResult](t, h.callWith(proto.VerbList, proto.ListArgs{}, &proto.Approval{Password: testPassword, RememberSeconds: 60}))

	secrets := []string{testPassword, "a wrong password, twelve+", string(tpmkey.AuthFromPassword([]byte(testPassword)))}
	texts := map[string]string{"audit": h.audit.String(), "log": h.log.String()}
	traced := 0
	filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(path)
			texts[path] = string(b)
			traced++
		}
		return nil
	})
	if traced == 0 {
		t.Fatal("no trace was written")
	}
	for name, text := range texts {
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("%s holds a secret", name)
			}
		}
	}
}

// resetDA forgets the wrong passwords of a test in the simulator.
func resetDA(t *testing.T) {
	t.Helper()
	tpm, err := simOpener(t)()
	if err != nil {
		t.Fatal(err)
	}
	lockoutCommand(t, tpm, ccDAReset)
}

// setDA sets the simulator to lock after tries wrong passwords, until the
// end of the test.
func setDA(t *testing.T, tries uint32) {
	t.Helper()
	setDAInterval(t, tries, daRecoverySeconds)
}

func setDAInterval(t *testing.T, tries, intervalSeconds uint32) {
	t.Helper()
	tpm, err := simOpener(t)()
	if err != nil {
		t.Fatal(err)
	}
	set := func(n, interval uint32) {
		lockoutCommand(t, tpm, ccDAParameters, n, interval, daRecoverySeconds)
		lockoutCommand(t, tpm, ccDAReset)
	}
	set(tries, intervalSeconds)
	t.Cleanup(func() { set(32, daRecoverySeconds) })
}

// Commands of the lockout hierarchy that go-tpm does not have.
const (
	ccDAReset         = 0x00000139 // TPM2_DictionaryAttackLockReset
	ccDAParameters    = 0x0000013A // TPM2_DictionaryAttackParameters
	daRecoverySeconds = 60
)

// lockoutCommand runs cc with the empty lockout auth of the simulator and
// params, each a UINT32.
func lockoutCommand(t *testing.T, tpm transport.TPM, cc uint32, params ...uint32) {
	t.Helper()
	be := binary.BigEndian
	cmd := be.AppendUint16(nil, uint16(tpm2.TPMSTSessions))
	cmd = be.AppendUint32(cmd, 0) // size, below
	cmd = be.AppendUint32(cmd, cc)
	cmd = be.AppendUint32(cmd, uint32(tpm2.TPMRHLockout))
	cmd = be.AppendUint32(cmd, 9) // one password session, empty
	cmd = be.AppendUint32(cmd, uint32(tpm2.TPMRSPW))
	cmd = append(cmd, 0, 0, 0, 0, 0) // nonce, attributes, hmac
	for _, p := range params {
		cmd = be.AppendUint32(cmd, p)
	}
	be.PutUint32(cmd[2:], uint32(len(cmd)))
	rsp, err := tpm.Send(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if rc := be.Uint32(rsp[6:10]); rc != 0 {
		t.Fatalf("command %#x: %v", cc, tpm2.TPMRC(rc))
	}
}

// An agent broker signs in the TPM with the auth value of its credential.
func TestAgentBrokerSignsWithTheKeyInTheTPM(t *testing.T) {
	for name, credential := range map[string]bool{"dev files": false, "credentials": true} {
		t.Run(name, func(t *testing.T) {
			h := start(t, setup{tpm: &tpmSetup{}, credential: credential, preprod: credential})
			res := decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
			if len(h.fake.Calls()) == 0 {
				t.Fatalf("no call reached the fake AEAT: %+v", res)
			}
		})
	}
}
