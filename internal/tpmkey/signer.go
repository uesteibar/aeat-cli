package tpmkey

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"sync"
	"time"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
)

// Signer signs with a key in the TPM. Each signature opens the TPM, makes
// the SRK, loads the key, signs and flushes both: nothing stays loaded,
// and the TPM is free for systemd-creds between signatures.
type Signer struct {
	open   Opener
	blob   Blob
	pub    crypto.PublicKey
	hashes []crypto.Hash // those the TPM signs with
	auth   []byte        // nil: each call brings its own, through ForContext
	mu     *sync.Mutex   // one signature at a time, for every copy
}

// hashes the signer may use, best first.
var signHashes = []crypto.Hash{crypto.SHA256, crypto.SHA384, crypto.SHA512}

var tpmHash = map[crypto.Hash]tpm2.TPMAlgID{
	crypto.SHA256: tpm2.TPMAlgSHA256,
	crypto.SHA384: tpm2.TPMAlgSHA384,
	crypto.SHA512: tpm2.TPMAlgSHA512,
}

// NewSigner reads blob and asks the TPM which hashes it signs with. auth
// may be nil when every call brings its own auth value.
func NewSigner(open Opener, blob Blob, auth []byte) (*Signer, error) {
	pub2B, err := tpm2.Unmarshal[tpm2.TPM2BPublic](blob.Public)
	if err != nil {
		return nil, fmt.Errorf("tpm: the key blob: %w", err)
	}
	area, err := pub2B.Contents()
	if err != nil {
		return nil, fmt.Errorf("tpm: the key blob: %w", err)
	}
	pub, err := publicKey(area)
	if err != nil {
		return nil, err
	}
	tpm, err := open()
	if err != nil {
		return nil, err
	}
	defer tpm.Close()
	hashes, err := supportedHashes(tpm)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(hashes, crypto.SHA256) {
		return nil, fmt.Errorf("%w: no SHA-256", ErrUnsupported)
	}
	return &Signer{open: open, blob: blob, pub: pub, hashes: hashes, auth: auth, mu: new(sync.Mutex)}, nil
}

func supportedHashes(tpm transport.TPM) ([]crypto.Hash, error) {
	rsp, err := tpm2.GetCapability{Capability: tpm2.TPMCapAlgs, Property: uint32(tpm2.TPMAlgSHA256), PropertyCount: 16}.Execute(tpm)
	if err != nil {
		return nil, fmt.Errorf("tpm: read the algorithms: %w", err)
	}
	algs, err := rsp.CapabilityData.Data.Algorithms()
	if err != nil {
		return nil, fmt.Errorf("tpm: read the algorithms: %w", err)
	}
	var out []crypto.Hash
	for _, h := range signHashes {
		if slices.ContainsFunc(algs.AlgProperties, func(p tpm2.TPMSAlgProperty) bool { return p.Alg == tpmHash[h] }) {
			out = append(out, h)
		}
	}
	return out, nil
}

// Public is the public key, the one of the certificate.
func (s *Signer) Public() crypto.PublicKey { return s.pub }

// WithAuth is a copy of s that signs with auth.
func (s *Signer) WithAuth(auth []byte) *Signer {
	c := *s
	c.auth = auth
	return &c
}

type authKey struct{}

// WithAuth gives ctx the auth value of the key for one call.
func WithAuth(ctx context.Context, auth []byte) context.Context {
	return context.WithValue(ctx, authKey{}, auth)
}

// ForContext is s with the auth value of ctx, when ctx has one.
func (s *Signer) ForContext(ctx context.Context) crypto.Signer {
	if auth, ok := ctx.Value(authKey{}).([]byte); ok {
		return s.WithAuth(auth)
	}
	return s
}

// SignatureSchemes are the TLS schemes s signs. RSA-PSS is not one: the
// salt length of a TPM is not always the one TLS checks, so an RSA key
// needs TLS 1.2 and PKCS #1 v1.5.
func (s *Signer) SignatureSchemes() []tls.SignatureScheme {
	if _, ok := s.pub.(*ecdsa.PublicKey); ok {
		return []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256}
	}
	pkcs1 := map[crypto.Hash]tls.SignatureScheme{
		crypto.SHA256: tls.PKCS1WithSHA256,
		crypto.SHA384: tls.PKCS1WithSHA384,
		crypto.SHA512: tls.PKCS1WithSHA512,
	}
	var out []tls.SignatureScheme
	for _, h := range s.hashes {
		out = append(out, pkcs1[h])
	}
	return out
}

// Sign signs digest in the TPM: RSASSA-PKCS1-v1_5 for an RSA key, ECDSA
// for an EC key. rand is not used: the TPM has its own.
func (s *Signer) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if _, pss := opts.(*rsa.PSSOptions); pss {
		return nil, fmt.Errorf("%w: RSA-PSS", ErrScheme)
	}
	h := opts.HashFunc()
	if !slices.Contains(s.hashes, h) {
		return nil, fmt.Errorf("%w: hash %v", ErrScheme, h)
	}
	if len(digest) != h.Size() {
		return nil, fmt.Errorf("tpm: a digest of %d bytes for %v", len(digest), h)
	}
	if len(s.auth) == 0 {
		return nil, ErrNoAuth
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tpm, err := s.open()
	if err != nil {
		return nil, err
	}
	defer tpm.Close()
	sig, err := s.sign(tpm, digest, tpmHash[h])
	var locked *LockedOutError
	if errors.As(err, &locked) {
		if l, lerr := readLockout(tpm); lerr == nil {
			locked.Wait = l.Interval
		}
	}
	return sig, err
}

func (s *Signer) sign(tpm transport.TPM, digest []byte, hash tpm2.TPMAlgID) ([]byte, error) {
	parent, err := createSRK(tpm)
	if err != nil {
		return nil, err
	}
	defer flush(tpm, parent.handle)
	key, err := loadKey(tpm, parent, s.blob)
	if err != nil {
		return nil, err
	}
	defer flush(tpm, key.Handle)

	alg := tpm2.TPMAlgRSASSA
	if _, ok := s.pub.(*ecdsa.PublicKey); ok {
		alg = tpm2.TPMAlgECDSA
	}
	rsp, err := tpm2.Sign{
		KeyHandle: tpm2.AuthHandle{Handle: key.Handle, Name: key.Name, Auth: session(parent, s.auth, false)},
		Digest:    tpm2.TPM2BDigest{Buffer: digest},
		InScheme: tpm2.TPMTSigScheme{Scheme: alg,
			Details: tpm2.NewTPMUSigScheme(alg, &tpm2.TPMSSchemeHash{HashAlg: hash})},
		Validation: tpm2.TPMTTKHashCheck{Tag: tpm2.TPMSTHashCheck, Hierarchy: tpm2.TPMRHNull},
	}.Execute(tpm)
	if err != nil {
		return nil, fmt.Errorf("tpm: sign: %w", mapErr(err))
	}
	if alg == tpm2.TPMAlgECDSA {
		ecc, err := rsp.Signature.Signature.ECDSA()
		if err != nil {
			return nil, fmt.Errorf("tpm: sign: %w", err)
		}
		return asn1.Marshal(struct{ R, S *big.Int }{
			new(big.Int).SetBytes(ecc.SignatureR.Buffer), new(big.Int).SetBytes(ecc.SignatureS.Buffer)})
	}
	r, err := rsp.Signature.Signature.RSASSA()
	if err != nil {
		return nil, fmt.Errorf("tpm: sign: %w", err)
	}
	return r.Sig.Buffer, nil
}

// Check signs a random digest and checks the signature with the public
// key: it proves the TPM, the blob and the auth value together.
func (s *Signer) Check() error {
	msg := make([]byte, sha256.Size)
	rand.Read(msg)
	digest := sha256.Sum256(msg)
	sig, err := s.Sign(nil, digest[:], crypto.SHA256)
	if err != nil {
		return err
	}
	switch k := s.pub.(type) {
	case *rsa.PublicKey:
		if err := rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig); err != nil {
			return fmt.Errorf("tpm: the signature does not verify: %w", err)
		}
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(k, digest[:], sig) {
			return errors.New("tpm: the signature does not verify")
		}
	}
	return nil
}

// LockedOutError is the TPM refusing every auth value after too many
// wrong ones. Wait is how long until the next try, at most; 0 when the TPM
// did not say.
type LockedOutError struct {
	Wait time.Duration
}

func (e *LockedOutError) Error() string {
	if e.Wait > 0 {
		return fmt.Sprintf("%v; the next try in at most %v", ErrLockedOut, e.Wait)
	}
	return ErrLockedOut.Error()
}

func (e *LockedOutError) Is(target error) bool { return target == ErrLockedOut }

// Lockout is the state of the dictionary attack protection of the TPM.
type Lockout struct {
	Failures uint32        // wrong auth values that count now
	MaxTries uint32        // failures that lock the TPM
	Interval time.Duration // one failure is forgotten after this
	Recovery time.Duration // after a lockout reset with the lockout auth
}

// Locked tells whether the TPM refuses every auth value now.
func (l Lockout) Locked() bool { return l.MaxTries > 0 && l.Failures >= l.MaxTries }

// Lockout reads the dictionary attack lockout state of the TPM.
func (s *Signer) Lockout() (Lockout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tpm, err := s.open()
	if err != nil {
		return Lockout{}, err
	}
	defer tpm.Close()
	return readLockout(tpm)
}

// ReadLockout reads the state of the dictionary attack protection.
func ReadLockout(open Opener) (Lockout, error) {
	tpm, err := open()
	if err != nil {
		return Lockout{}, err
	}
	defer tpm.Close()
	return readLockout(tpm)
}

func readLockout(tpm transport.TPM) (Lockout, error) {
	rsp, err := tpm2.GetCapability{Capability: tpm2.TPMCapTPMProperties,
		Property: uint32(tpm2.TPMPTLockoutCounter), PropertyCount: 4}.Execute(tpm)
	if err != nil {
		return Lockout{}, fmt.Errorf("tpm: read the lockout state: %w", err)
	}
	props, err := rsp.CapabilityData.Data.TPMProperties()
	if err != nil {
		return Lockout{}, fmt.Errorf("tpm: read the lockout state: %w", err)
	}
	var l Lockout
	for _, p := range props.TPMProperty {
		switch p.Property {
		case tpm2.TPMPTLockoutCounter:
			l.Failures = p.Value
		case tpm2.TPMPTMaxAuthFail:
			l.MaxTries = p.Value
		case tpm2.TPMPTLockoutInterval:
			l.Interval = time.Duration(p.Value) * time.Second
		case tpm2.TPMPTLockoutRecovery:
			l.Recovery = time.Duration(p.Value) * time.Second
		}
	}
	return l, nil
}

// Auth values are 32 printable bytes: the TPM drops trailing zero bytes of
// an auth value, and these have none.
const (
	authBytes      = 24
	passwordDomain = "aeat-cli tpm key auth v1\x00"
)

// RandomAuth is a new random auth value.
func RandomAuth() ([]byte, error) {
	b := make([]byte, authBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	defer clear(b)
	return base64.RawURLEncoding.AppendEncode(nil, b), nil
}

// AuthFromPassword is the auth value of a password. Nothing is stored
// that could give it back: the TPM alone checks it, and its dictionary
// attack protection limits the guesses.
func AuthFromPassword(password []byte) []byte {
	h := sha256.New()
	h.Write([]byte(passwordDomain))
	h.Write(password)
	sum := h.Sum(nil)
	defer clear(sum)
	return base64.RawURLEncoding.AppendEncode(nil, sum[:authBytes])
}

// PEM block types of the key file.
const (
	pemCertificate = "CERTIFICATE"
	pemPublic      = "TPM2 KEY PUBLIC"
	pemPrivate     = "TPM2 KEY PRIVATE"
)

// EncodeFile writes the key file the broker loads: the chain, leaf first,
// then the blob. The blob is useless without this TPM.
func EncodeFile(chain []*x509.Certificate, b Blob) ([]byte, error) {
	var buf bytes.Buffer
	for _, c := range chain {
		if err := pem.Encode(&buf, &pem.Block{Type: pemCertificate, Bytes: c.Raw}); err != nil {
			return nil, err
		}
	}
	for _, blk := range []*pem.Block{{Type: pemPublic, Bytes: b.Public}, {Type: pemPrivate, Bytes: b.Private}} {
		if err := pem.Encode(&buf, blk); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// DecodeFile reads a key file of EncodeFile.
func DecodeFile(data []byte) ([]*x509.Certificate, Blob, error) {
	var chain []*x509.Certificate
	var b Blob
	for rest := data; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case pemCertificate:
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, Blob{}, fmt.Errorf("tpm: the key file: %w", err)
			}
			chain = append(chain, c)
		case pemPublic:
			b.Public = block.Bytes
		case pemPrivate:
			b.Private = block.Bytes
		default:
			return nil, Blob{}, fmt.Errorf("tpm: the key file has a block %q", block.Type)
		}
	}
	if len(chain) == 0 || b.Public == nil || b.Private == nil {
		return nil, Blob{}, errors.New("tpm: the key file lacks the certificate or the key")
	}
	return chain, b, nil
}
