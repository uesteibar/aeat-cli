//go:build !darwin || !cgo

package keychain

import (
	"context"
	"crypto"
	"io"
)

// Keychain is a macOS file keychain; outside macOS (or without cgo) every
// call fails.
type Keychain struct{}

type identity struct{}

func Create(string, []byte) (*Keychain, error)     { return nil, ErrUnsupported }
func Open(string) (*Keychain, error)               { return nil, ErrUnsupported }
func (*Keychain) Close()                           {}
func (*Keychain) Unlock([]byte) error              { return ErrUnsupported }
func (*Keychain) Lock() error                      { return ErrUnsupported }
func (*Keychain) autoLock() error                  { return ErrUnsupported }
func (*Keychain) ChangePassword(_, _ []byte) error { return ErrUnsupported }
func (*Keychain) ImportKey([]byte, []string) error { return ErrUnsupported }
func (*Keychain) AddCertificate([]byte) error      { return ErrUnsupported }
func (*Keychain) Allow([]string) error             { return ErrUnsupported }
func (*Keychain) Apps() ([]string, error)          { return nil, ErrUnsupported }
func (*Keychain) identity() (*identity, error)     { return nil, ErrUnsupported }
func (*identity) close()                           {}
func (*identity) Public() crypto.PublicKey         { return nil }
func (*identity) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, ErrUnsupported
}

// Signer signs with the key of a keychain; outside macOS it never opens.
type Signer struct{}

// OpenSigner fails outside macOS.
func OpenSigner(string, bool) (*Signer, error) { return nil, ErrUnsupported }

func (*Signer) Public() crypto.PublicKey                                  { return nil }
func (*Signer) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) { return nil, ErrUnsupported }
func (s *Signer) ForContext(context.Context) crypto.Signer                { return s }
func (*Signer) CheckAuth([]byte) error                                    { return ErrUnsupported }
func (*Signer) AuthFromPassword([]byte) []byte                            { return nil }
func (*Signer) WithAuth(ctx context.Context, _ []byte) context.Context    { return ctx }
