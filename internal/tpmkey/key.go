// Package tpmkey keeps the private key of the certificate inside the TPM.
// Setup imports the key under the storage root key (SRK) of the owner
// hierarchy. The TPM gives back a blob that only this TPM can load; the key
// itself never leaves the TPM again. The broker signs through a Signer.
//
// The SRK is made again from the standard template each time it is needed:
// the same TPM gives the same SRK, and nothing goes into the NV memory of
// the TPM.
//
// What the imported key may do is set by its attributes:
//   - sign, and never decrypt;
//   - userWithAuth: a signature needs the auth value;
//   - fixedTPM and fixedParent clear: TPM2_Import refuses an object with
//     either set (TPM_RC_ATTRIBUTES), as only a key born in the TPM can
//     have them;
//   - an empty authPolicy: TPM2_Duplicate needs a policy session whose
//     digest matches authPolicy, and no policy digest matches an empty
//     one, so the key cannot be duplicated out of the TPM;
//   - adminWithPolicy clear: the auth value changes the auth value;
//   - noDA clear: a wrong auth value counts for the dictionary attack
//     protection of the TPM.
package tpmkey

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"sync"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
)

// Errors of the TPM. A LockedOutError is also ErrLockedOut.
var (
	ErrUnsupported = errors.New("tpm: the TPM cannot hold this key")
	ErrWrongAuth   = errors.New("tpm: wrong authorization")
	ErrLockedOut   = errors.New("tpm: locked out after too many wrong authorizations")
	ErrNoAuth      = errors.New("tpm: no authorization for the key")
	ErrScheme      = errors.New("tpm: signature scheme not supported")
)

const (
	nonceSize = 16
	aesBits   = 128
	p256Bytes = 32

	uncompressed = 0x04 // the first byte of an uncompressed EC point
)

// Blob is a key imported under the SRK of one TPM: TPM2B_PUBLIC and
// TPM2B_PRIVATE as the TPM writes them. The private part is encrypted by
// the TPM; no other TPM can load it.
type Blob struct {
	Public  []byte
	Private []byte
}

// srk is the storage root key, loaded.
type srk struct {
	handle tpm2.TPMHandle
	name   tpm2.TPM2BName
	public tpm2.TPMTPublic
}

func createSRK(tpm transport.TPM) (srk, error) {
	rsp, err := tpm2.CreatePrimary{
		PrimaryHandle: tpm2.TPMRHOwner,
		InPublic:      tpm2.New2B(tpm2.ECCSRKTemplate),
	}.Execute(tpm)
	if err != nil {
		return srk{}, fmt.Errorf("tpm: create the SRK: %w", mapErr(err))
	}
	pub, err := rsp.OutPublic.Contents()
	if err != nil {
		flush(tpm, rsp.ObjectHandle)
		return srk{}, fmt.Errorf("tpm: the SRK: %w", err)
	}
	return srk{handle: rsp.ObjectHandle, name: rsp.Name, public: *pub}, nil
}

func flush(tpm transport.TPM, h tpm2.TPMHandle) {
	tpm2.FlushContext{FlushHandle: h}.Execute(tpm)
}

// flushTransient flushes every transient object of the TPM.
func flushTransient(tpm transport.TPM) {
	rsp, err := tpm2.GetCapability{Capability: tpm2.TPMCapHandles,
		Property: uint32(tpm2.TPMHTTransient) << 24, PropertyCount: 16}.Execute(tpm)
	if err != nil {
		return
	}
	handles, err := rsp.CapabilityData.Data.Handles()
	if err != nil {
		return
	}
	for _, h := range handles.Handle {
		flush(tpm, h)
	}
}

// session authorizes a use of the key with auth. It is salted with the
// SRK, so the bus between CPU and TPM never shows anything that would let
// someone test guesses of auth offline. in encrypts the first parameter
// of the command, for a new auth value.
func session(parent srk, auth []byte, in bool) tpm2.Session {
	opts := []tpm2.AuthOption{tpm2.Auth(auth), tpm2.Salted(parent.handle, parent.public)}
	if in {
		opts = append(opts, tpm2.AESEncryption(aesBits, tpm2.EncryptIn))
	}
	return tpm2.HMAC(tpm2.TPMAlgSHA256, nonceSize, opts...)
}

// publicArea is the public area of the key, with the attributes of the
// package comment and no scheme: each signature names its own.
func publicArea(pub crypto.PublicKey) (tpm2.TPMTPublic, error) {
	attrs := tpm2.TPMAObject{SignEncrypt: true, UserWithAuth: true}
	switch k := pub.(type) {
	case *rsa.PublicKey:
		exp := uint32(0) // the default, 65537
		if k.E != 65537 {
			exp = uint32(k.E)
		}
		return tpm2.TPMTPublic{
			Type:             tpm2.TPMAlgRSA,
			NameAlg:          tpm2.TPMAlgSHA256,
			ObjectAttributes: attrs,
			Parameters: tpm2.NewTPMUPublicParms(tpm2.TPMAlgRSA, &tpm2.TPMSRSAParms{
				Symmetric: tpm2.TPMTSymDefObject{Algorithm: tpm2.TPMAlgNull},
				Scheme:    tpm2.TPMTRSAScheme{Scheme: tpm2.TPMAlgNull},
				KeyBits:   tpm2.TPMIRSAKeyBits(k.N.BitLen()),
				Exponent:  exp,
			}),
			Unique: tpm2.NewTPMUPublicID(tpm2.TPMAlgRSA, &tpm2.TPM2BPublicKeyRSA{Buffer: k.N.Bytes()}),
		}, nil
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return tpm2.TPMTPublic{}, fmt.Errorf("%w: curve %s", ErrUnsupported, k.Curve.Params().Name)
		}
		x, y, err := ecPoint(k)
		if err != nil {
			return tpm2.TPMTPublic{}, err
		}
		return tpm2.TPMTPublic{
			Type:             tpm2.TPMAlgECC,
			NameAlg:          tpm2.TPMAlgSHA256,
			ObjectAttributes: attrs,
			Parameters: tpm2.NewTPMUPublicParms(tpm2.TPMAlgECC, &tpm2.TPMSECCParms{
				Symmetric: tpm2.TPMTSymDefObject{Algorithm: tpm2.TPMAlgNull},
				Scheme:    tpm2.TPMTECCScheme{Scheme: tpm2.TPMAlgNull},
				CurveID:   tpm2.TPMECCNistP256,
				KDF:       tpm2.TPMTKDFScheme{Scheme: tpm2.TPMAlgNull},
			}),
			Unique: tpm2.NewTPMUPublicID(tpm2.TPMAlgECC, &tpm2.TPMSECCPoint{
				X: tpm2.TPM2BECCParameter{Buffer: x},
				Y: tpm2.TPM2BECCParameter{Buffer: y},
			}),
		}, nil
	}
	return tpm2.TPMTPublic{}, fmt.Errorf("%w: key of type %T", ErrUnsupported, pub)
}

// ecPoint is the point of a P-256 key, each coordinate in 32 bytes.
func ecPoint(k *ecdsa.PublicKey) (x, y []byte, err error) {
	raw, err := k.Bytes() // 0x04 || X || Y
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return raw[1 : 1+p256Bytes], raw[1+p256Bytes:], nil
}

// sensitiveArea is the private part of key with auth. The caller clears
// what it returns.
func sensitiveArea(key crypto.Signer, auth []byte) ([]byte, error) {
	s := tpm2.TPMTSensitive{AuthValue: tpm2.TPM2BAuth{Buffer: auth}}
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if len(k.Primes) != 2 {
			return nil, fmt.Errorf("%w: RSA key with %d primes", ErrUnsupported, len(k.Primes))
		}
		p := k.Primes[0].FillBytes(make([]byte, (k.N.BitLen()+15)/16))
		defer clear(p)
		s.SensitiveType = tpm2.TPMAlgRSA
		s.Sensitive = tpm2.NewTPMUSensitiveComposite(tpm2.TPMAlgRSA, &tpm2.TPM2BPrivateKeyRSA{Buffer: p})
	case *ecdsa.PrivateKey:
		d, err := k.Bytes()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		defer clear(d)
		s.SensitiveType = tpm2.TPMAlgECC
		s.Sensitive = tpm2.NewTPMUSensitiveComposite(tpm2.TPMAlgECC, &tpm2.TPM2BECCParameter{Buffer: d})
	default:
		return nil, fmt.Errorf("%w: key of type %T", ErrUnsupported, key)
	}
	return tpm2.Marshal(s), nil
}

// Import puts key into the TPM under the SRK, with auth as its auth value,
// and returns the blob to keep. The key goes to the TPM wrapped for the
// SRK, so the bus never carries it in the clear.
func Import(tpm transport.TPM, key crypto.Signer, auth []byte) (Blob, error) {
	pub, err := publicArea(key.Public())
	if err != nil {
		return Blob{}, err
	}
	return importArea(tpm, pub, key, auth)
}

func importArea(tpm transport.TPM, pub tpm2.TPMTPublic, key crypto.Signer, auth []byte) (Blob, error) {
	parent, err := createSRK(tpm)
	if err != nil {
		return Blob{}, err
	}
	defer flush(tpm, parent.handle)
	sens, err := sensitiveArea(key, auth)
	if err != nil {
		return Blob{}, err
	}
	defer clear(sens)
	name, err := tpm2.ObjectName(&pub)
	if err != nil {
		return Blob{}, fmt.Errorf("tpm: %w", err)
	}
	wrapKey, err := tpm2.ImportEncapsulationKey(&parent.public)
	if err != nil {
		return Blob{}, fmt.Errorf("tpm: %w", err)
	}
	dup, seed, err := tpm2.CreateDuplicate(rand.Reader, wrapKey, name.Buffer, sens)
	if err != nil {
		return Blob{}, fmt.Errorf("tpm: wrap the key: %w", err)
	}
	rsp, err := tpm2.Import{
		ParentHandle: tpm2.AuthHandle{Handle: parent.handle, Name: parent.name, Auth: tpm2.PasswordAuth(nil)},
		ObjectPublic: tpm2.New2B(pub),
		Duplicate:    tpm2.TPM2BPrivate{Buffer: dup},
		InSymSeed:    tpm2.TPM2BEncryptedSecret{Buffer: seed},
	}.Execute(tpm)
	if err != nil {
		return Blob{}, fmt.Errorf("tpm: import: %w", mapErr(err))
	}
	return Blob{Public: tpm2.Marshal(tpm2.New2B(pub)), Private: tpm2.Marshal(rsp.OutPrivate)}, nil
}

// loadKey loads blob under parent.
func loadKey(tpm transport.TPM, parent srk, b Blob) (tpm2.NamedHandle, error) {
	pub, err := tpm2.Unmarshal[tpm2.TPM2BPublic](b.Public)
	if err != nil {
		return tpm2.NamedHandle{}, fmt.Errorf("tpm: the key blob: %w", err)
	}
	priv, err := tpm2.Unmarshal[tpm2.TPM2BPrivate](b.Private)
	if err != nil {
		return tpm2.NamedHandle{}, fmt.Errorf("tpm: the key blob: %w", err)
	}
	rsp, err := tpm2.Load{
		ParentHandle: tpm2.AuthHandle{Handle: parent.handle, Name: parent.name, Auth: tpm2.PasswordAuth(nil)},
		InPrivate:    *priv,
		InPublic:     *pub,
	}.Execute(tpm)
	if err != nil {
		return tpm2.NamedHandle{}, fmt.Errorf("tpm: load the key: %w", mapErr(err))
	}
	return tpm2.NamedHandle{Handle: rsp.ObjectHandle, Name: rsp.Name}, nil
}

// ChangeAuth gives the key of b the auth value newAuth and returns the new
// blob. The old blob still loads with the old auth value: the caller
// replaces it everywhere it was kept.
func ChangeAuth(open Opener, b Blob, oldAuth, newAuth []byte) (Blob, error) {
	tpm, err := open()
	if err != nil {
		return Blob{}, err
	}
	defer tpm.Close()
	parent, err := createSRK(tpm)
	if err != nil {
		return Blob{}, err
	}
	defer flush(tpm, parent.handle)
	h, err := loadKey(tpm, parent, b)
	if err != nil {
		return Blob{}, err
	}
	defer flush(tpm, h.Handle)
	rsp, err := tpm2.ObjectChangeAuth{
		ObjectHandle: tpm2.AuthHandle{Handle: h.Handle, Name: h.Name, Auth: session(parent, oldAuth, true)},
		ParentHandle: tpm2.NamedHandle{Handle: parent.handle, Name: parent.name},
		NewAuth:      tpm2.TPM2BAuth{Buffer: newAuth},
	}.Execute(tpm)
	if err != nil {
		return Blob{}, fmt.Errorf("tpm: change the auth value: %w", mapErr(err))
	}
	return Blob{Public: b.Public, Private: tpm2.Marshal(rsp.OutPrivate)}, nil
}

// Supported checks that the TPM can hold a key like pub: it imports a
// throwaway key of the same type and size, signs with it and checks the
// signature. Its errors are ErrUnsupported, or an error to open the TPM.
func Supported(open Opener, pub crypto.PublicKey) error {
	var key crypto.Signer
	var err error
	switch k := pub.(type) {
	case *rsa.PublicKey:
		key, err = probeRSA(k.N.BitLen())
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return fmt.Errorf("%w: curve %s", ErrUnsupported, k.Curve.Params().Name)
		}
		key, err = ecdsa.GenerateKey(k.Curve, rand.Reader)
	default:
		return fmt.Errorf("%w: key of type %T", ErrUnsupported, pub)
	}
	if err != nil {
		return err
	}
	auth, err := RandomAuth()
	if err != nil {
		return err
	}
	tpm, err := open()
	if err != nil {
		return err
	}
	blob, err := Import(tpm, key, auth)
	tpm.Close()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	s, err := NewSigner(open, blob, auth)
	if err == nil {
		err = s.Check()
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return nil
}

// probes are the throwaway RSA keys of Supported, by size: a process makes
// each one once, as an RSA key takes long to make and a run checks twice.
var probes sync.Map

func probeRSA(bits int) (*rsa.PrivateKey, error) {
	if k, ok := probes.Load(bits); ok {
		return k.(*rsa.PrivateKey), nil
	}
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, err
	}
	actual, _ := probes.LoadOrStore(bits, k)
	return actual.(*rsa.PrivateKey), nil
}

// ProbeKey is the public key that a check before the certificate is read
// uses: RSA of ProbeBits, the key of the certificates of the FNMT.
func ProbeKey() (crypto.PublicKey, error) {
	k, err := probeRSA(ProbeBits)
	if err != nil {
		return nil, err
	}
	return k.Public(), nil
}

// ProbeBits is the size of the key of ProbeKey.
const ProbeBits = 2048

// mapErr gives the errors of a wrong auth value their own kind.
func mapErr(err error) error {
	switch {
	case errors.Is(err, tpm2.TPMRCAuthFail), errors.Is(err, tpm2.TPMRCBadAuth):
		return fmt.Errorf("%w: %v", ErrWrongAuth, err)
	case errors.Is(err, tpm2.TPMRCLockout):
		return &LockedOutError{}
	}
	return err
}

// publicKey is the Go key of a public area.
func publicKey(pub *tpm2.TPMTPublic) (crypto.PublicKey, error) {
	switch pub.Type {
	case tpm2.TPMAlgRSA:
		parms, err := pub.Parameters.RSADetail()
		if err != nil {
			return nil, err
		}
		n, err := pub.Unique.RSA()
		if err != nil {
			return nil, err
		}
		return tpm2.RSAPub(parms, n)
	case tpm2.TPMAlgECC:
		point, err := pub.Unique.ECC()
		if err != nil {
			return nil, err
		}
		if len(point.X.Buffer) > p256Bytes || len(point.Y.Buffer) > p256Bytes {
			return nil, fmt.Errorf("%w: not a P-256 point", ErrUnsupported)
		}
		raw := make([]byte, 1+2*p256Bytes)
		raw[0] = uncompressed
		copy(raw[1+p256Bytes-len(point.X.Buffer):], point.X.Buffer)
		copy(raw[1+2*p256Bytes-len(point.Y.Buffer):], point.Y.Buffer)
		return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	}
	return nil, fmt.Errorf("%w: key type %v", ErrUnsupported, pub.Type)
}
