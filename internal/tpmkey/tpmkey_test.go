package tpmkey

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
	"github.com/google/go-tpm/tpm2/transport/simulator"
)

// The simulator is one per process: the tests share it, one at a time.
var (
	simOnce sync.Once
	simTPM  transport.TPMCloser
	simErr  error
	simMu   sync.Mutex
)

type noClose struct{ transport.TPM }

func (noClose) Close() error { return nil }

// sim gives the test the simulator and an Opener on it.
func sim(t *testing.T) (transport.TPM, Opener) {
	t.Helper()
	simOnce.Do(func() { simTPM, simErr = simulator.OpenSimulator() })
	if simErr != nil {
		t.Fatalf("simulator: %v", simErr)
	}
	simMu.Lock()
	t.Cleanup(simMu.Unlock)
	return simTPM, func() (transport.TPMCloser, error) { return noClose{simTPM}, nil }
}

var testAuth = []byte("0123456789abcdef0123456789abcdef")

func rsaKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRSA2048SignsPKCS1v15SHA256(t *testing.T) {
	tpm, open := sim(t)
	key := rsaKey(t)
	blob, err := Import(tpm, key, testAuth)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	s, err := NewSigner(open, blob, testAuth)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	if !key.PublicKey.Equal(s.Public()) {
		t.Fatal("the signer has another public key")
	}
	digest := sha256.Sum256([]byte("handshake"))
	sig, err := s.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("the signature does not verify: %v", err)
	}
}

func TestRSASignerRefusesPSS(t *testing.T) {
	tpm, open := sim(t)
	key := rsaKey(t)
	blob, err := Import(tpm, key, testAuth)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(open, blob, testAuth)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("handshake"))
	_, err = s.Sign(rand.Reader, digest[:], &rsa.PSSOptions{Hash: crypto.SHA256, SaltLength: rsa.PSSSaltLengthEqualsHash})
	if !errors.Is(err, ErrScheme) {
		t.Fatalf("Sign with PSS: %v, want ErrScheme", err)
	}
}

func TestECDSAP256Signs(t *testing.T) {
	tpm, open := sim(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := Import(tpm, key, testAuth)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	s, err := NewSigner(open, blob, testAuth)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("handshake"))
	sig, err := s.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if !ecdsa.VerifyASN1(&key.PublicKey, digest[:], sig) {
		t.Fatal("the signature does not verify")
	}
}

// load puts the imported key in the TPM for a test of what it allows.
func load(t *testing.T, tpm transport.TPM, blob Blob) tpm2.NamedHandle {
	t.Helper()
	parent, err := createSRK(tpm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flush(tpm, parent.handle) })
	h, err := loadKey(tpm, parent, blob)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flush(tpm, h.Handle) })
	return h
}

func TestImportedKeyCannotBeDuplicated(t *testing.T) {
	tpm, _ := sim(t)
	blob, err := Import(tpm, rsaKey(t), testAuth)
	if err != nil {
		t.Fatal(err)
	}
	h := load(t, tpm, blob)
	pub, err := tpm2.Unmarshal[tpm2.TPM2BPublic](blob.Public)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := pub.Contents()
	if err != nil {
		t.Fatal(err)
	}
	a := attrs.ObjectAttributes
	if !a.SignEncrypt || a.Decrypt || a.Restricted || !a.UserWithAuth || a.AdminWithPolicy || a.NoDA {
		t.Fatalf("attributes %+v", a)
	}
	if len(attrs.AuthPolicy.Buffer) != 0 {
		t.Fatal("the key has an auth policy")
	}
	dup := func(s tpm2.Session) error {
		_, err := tpm2.Duplicate{
			ObjectHandle:    tpm2.AuthHandle{Handle: h.Handle, Name: h.Name, Auth: s},
			NewParentHandle: tpm2.TPMRHNull,
			Symmetric:       tpm2.TPMTSymDef{Algorithm: tpm2.TPMAlgNull},
		}.Execute(tpm)
		return err
	}
	if err := dup(tpm2.PasswordAuth(testAuth)); err == nil {
		t.Fatal("Duplicate with the auth value worked")
	}
	policy := tpm2.Policy(tpm2.TPMAlgSHA256, 16, func(tpm transport.TPM, handle tpm2.TPMISHPolicy, _ tpm2.TPM2BNonce) error {
		_, err := tpm2.PolicyCommandCode{PolicySession: handle, Code: tpm2.TPMCCDuplicate}.Execute(tpm)
		return err
	})
	if err := dup(policy); err == nil {
		t.Fatal("Duplicate with a policy session worked")
	}
}

func TestImportRefusesFixedTPMAndFixedParent(t *testing.T) {
	tpm, _ := sim(t)
	key := rsaKey(t)
	tpl, err := publicArea(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	tpl.ObjectAttributes.FixedTPM = true
	tpl.ObjectAttributes.FixedParent = true
	_, err = importArea(tpm, tpl, key, testAuth)
	if !errors.Is(err, tpm2.TPMRCAttributes) {
		t.Fatalf("Import with fixedTPM and fixedParent: %v, want TPM_RC_ATTRIBUTES", err)
	}
}

func TestWrongAuthAndLockout(t *testing.T) {
	tpm, open := sim(t)
	setDA(t, tpm, 2)
	blob, err := Import(tpm, rsaKey(t), testAuth)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(open, blob, []byte("wrong-wrong-wrong-wrong-wrong-wr"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("x"))
	for range 2 {
		if _, err := s.Sign(rand.Reader, digest[:], crypto.SHA256); !errors.Is(err, ErrWrongAuth) {
			t.Fatalf("Sign with a wrong auth: %v, want ErrWrongAuth", err)
		}
	}
	_, err = s.WithAuth(testAuth).Sign(rand.Reader, digest[:], crypto.SHA256)
	var locked *LockedOutError
	if !errors.As(err, &locked) || !errors.Is(err, ErrLockedOut) {
		t.Fatalf("Sign after the tries: %v, want a lockout", err)
	}
	if locked.Wait <= 0 {
		t.Fatalf("lockout without a wait: %+v", locked)
	}
	st, err := ReadLockout(open)
	if err != nil || !st.Locked() {
		t.Fatalf("ReadLockout: %+v, %v", st, err)
	}
}

// setDA sets the dictionary attack protection of the simulator to tries
// failures, and clears it at the end of the test.
func setDA(t *testing.T, tpm transport.TPM, tries uint32) {
	t.Helper()
	set := func(n uint32) {
		lockoutCommand(t, tpm, ccDAParameters, n, daRecoverySeconds, daRecoverySeconds)
		resetDA(t, tpm)
	}
	set(tries)
	t.Cleanup(func() { set(32) })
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

func TestChangeAuth(t *testing.T) {
	tpm, open := sim(t)
	key := rsaKey(t)
	blob, err := Import(tpm, key, testAuth)
	if err != nil {
		t.Fatal(err)
	}
	newAuth := AuthFromPassword([]byte("a long new password"))
	changed, err := ChangeAuth(open, blob, testAuth, newAuth)
	if err != nil {
		t.Fatalf("ChangeAuth: %v", err)
	}
	digest := sha256.Sum256([]byte("x"))
	s, err := NewSigner(open, changed, newAuth)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sign(rand.Reader, digest[:], crypto.SHA256); err != nil {
		t.Fatalf("Sign with the new auth: %v", err)
	}
	if _, err := s.WithAuth(testAuth).Sign(rand.Reader, digest[:], crypto.SHA256); !errors.Is(err, ErrWrongAuth) {
		t.Fatalf("Sign with the old auth: %v, want ErrWrongAuth", err)
	}
	resetDA(t, tpm)
}

// resetDA clears the failures a test made on purpose.
func resetDA(t *testing.T, tpm transport.TPM) {
	t.Helper()
	lockoutCommand(t, tpm, ccDAReset)
}

func TestSupported(t *testing.T) {
	_, open := sim(t)
	for name, pub := range map[string]crypto.PublicKey{
		"RSA 2048":    rsaKey(t).Public(),
		"ECDSA P-256": mustEC(t, elliptic.P256()).Public(),
	} {
		if err := Supported(open, pub); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := Supported(open, mustEC(t, elliptic.P224()).Public()); !errors.Is(err, ErrUnsupported) {
		t.Errorf("P-224: %v, want ErrUnsupported", err)
	}
}

func mustEC(t *testing.T, c elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(c, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestForContextTakesTheAuthOfTheCall(t *testing.T) {
	tpm, open := sim(t)
	blob, err := Import(tpm, rsaKey(t), testAuth)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(open, blob, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("x"))
	if _, err := s.Sign(rand.Reader, digest[:], crypto.SHA256); !errors.Is(err, ErrNoAuth) {
		t.Fatalf("Sign without an auth: %v, want ErrNoAuth", err)
	}
	ctx := WithAuth(context.Background(), testAuth)
	if _, err := s.ForContext(ctx).Sign(rand.Reader, digest[:], crypto.SHA256); err != nil {
		t.Fatalf("Sign with the auth of the context: %v", err)
	}
}

func TestKeyFileRoundTrip(t *testing.T) {
	tpm, _ := sim(t)
	key := rsaKey(t)
	blob, err := Import(tpm, key, testAuth)
	if err != nil {
		t.Fatal(err)
	}
	leaf := selfSigned(t, key)
	data, err := EncodeFile([]*x509.Certificate{leaf}, blob)
	if err != nil {
		t.Fatal(err)
	}
	chain, got, err := DecodeFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 1 || !chain[0].Equal(leaf) {
		t.Fatal("the chain changed on the way")
	}
	if !bytes.Equal(got.Public, blob.Public) || !bytes.Equal(got.Private, blob.Private) {
		t.Fatal("the blob changed on the way")
	}
	if _, _, err := DecodeFile(data[:len(data)/2]); err == nil {
		t.Fatal("a cut file was read")
	}
}

func selfSigned(t *testing.T, key crypto.Signer) *x509.Certificate {
	t.Helper()
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
