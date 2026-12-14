// Package keychain keeps the private key of the broker in a macOS file
// keychain: imported once, not extractable, and usable only by the aeat
// binaries that its access list names (by code hash, not by path). The
// keychain lives in the state directory of the broker user, _aeat, with
// the certificate chain and, for an agent broker, the random password.
//
// Setup and update change the keychain through the installed binary run
// as _aeat: Do runs one Request there (aeat broker keychain). The calls to
// Security.framework build only on macOS; elsewhere they return
// ErrUnsupported.
package keychain

import (
	"context"
	"crypto"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"path/filepath"
)

// Files of the state directory.
const (
	File         = "aeat.keychain-db" // the keychain
	PasswordFile = "keychain.pw"      // the random password of an agent broker
	SaltFile     = "keychain.salt"    // the salt of the password of a human broker
	ChainFile    = "chain.pem"        // the certificate chain, leaf first
)

// Path is the keychain file of the state directory dir.
func Path(dir string) string { return filepath.Join(dir, File) }

var (
	// ErrUnsupported: the keychain needs macOS.
	ErrUnsupported = errors.New("keychain: needs macOS")
	// ErrWrongPassword: the keychain refused the password.
	ErrWrongPassword = errors.New("keychain: wrong password")
	// ErrNotAuthorized: the keychain opened, but its access list does not
	// name this binary.
	ErrNotAuthorized = errors.New("keychain: this binary is not authorized in the keychain")
	// ErrNoAuth: a human broker signs only with the password of the call.
	ErrNoAuth = errors.New("keychain: no password for this call")
)

const (
	passwordBytes = 32
	saltBytes     = 16
	// The password of a human broker is the key derived from the password
	// that the person types: PBKDF2-SHA256 with the salt of the
	// installation. The keychain applies its own derivation on top.
	kdfIterations = 600000
	kdfBytes      = 32
)

// RandomPassword is the password of the keychain of an agent broker.
func RandomPassword() ([]byte, error) { return randomHex(passwordBytes) }

// RandomSalt is the salt of the password of a human broker.
func RandomSalt() ([]byte, error) { return randomHex(saltBytes) }

func randomHex(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	out := make([]byte, hex.EncodedLen(n))
	hex.Encode(out, b)
	clear(b)
	return out, nil
}

// PasswordFrom is the keychain password of a human broker: derived from
// the password that the person types, never stored.
func PasswordFrom(secret, salt []byte) []byte {
	key, err := pbkdf2.Key(sha256.New, string(secret), salt, kdfIterations, kdfBytes)
	if err != nil {
		// Only a key length out of range fails, and kdfBytes is fixed.
		panic(err)
	}
	out := make([]byte, hex.EncodedLen(len(key)))
	hex.Encode(out, key)
	clear(key)
	return out
}

const (
	pemCertificate   = "CERTIFICATE"
	pemRSAPrivateKey = "RSA PRIVATE KEY"
)

// ErrNotRSA: the keychain takes an RSA key only (the import of the raw
// PKCS #1 key is the one measured not extractable).
var ErrNotRSA = errors.New("keychain: the key of the certificate is not RSA")

// KeyPEM is the PKCS #1 PEM of an RSA key, as the keychain imports it.
// It holds the key: keep it in memory only.
func KeyPEM(key crypto.Signer) ([]byte, error) {
	k, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, ErrNotRSA
	}
	der := x509.MarshalPKCS1PrivateKey(k)
	defer clear(der)
	return pem.EncodeToMemory(&pem.Block{Type: pemRSAPrivateKey, Bytes: der}), nil
}

// EncodeChain is the chain file: the certificates, leaf first, as PEM.
func EncodeChain(chain []*x509.Certificate) []byte {
	var out []byte
	for _, c := range chain {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: pemCertificate, Bytes: c.Raw})...)
	}
	return out
}

// DecodeChain reads a chain file.
func DecodeChain(data []byte) ([]*x509.Certificate, error) {
	var chain []*x509.Certificate
	for rest := data; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != pemCertificate {
			return nil, fmt.Errorf("keychain: chain: PEM block %q", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("keychain: chain: %w", err)
		}
		chain = append(chain, c)
	}
	if len(chain) == 0 {
		return nil, errors.New("keychain: chain: no certificate")
	}
	return chain, nil
}

type authKey struct{}

// WithAuth gives ctx the keychain password of one call of a human broker.
func WithAuth(ctx context.Context, password []byte) context.Context {
	return context.WithValue(ctx, authKey{}, password)
}

func authFrom(ctx context.Context) []byte {
	a, _ := ctx.Value(authKey{}).([]byte)
	return a
}
