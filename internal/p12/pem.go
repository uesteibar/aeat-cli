package p12

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"time"
)

const (
	pemCertificate = "CERTIFICATE"
	pemPrivateKey  = "PRIVATE KEY"
)

// PEM encodes the identity as the bundle LoadPEM reads: the chain, leaf
// first, then the PKCS#8 key. It holds the key: keep it in memory only.
func (id *Identity) PEM() ([]byte, error) {
	return EncodePEM(id.Chain, id.Signer)
}

// EncodePEM writes chain, then the PKCS#8 form of key, as PEM blocks.
func EncodePEM(chain []*x509.Certificate, key crypto.Signer) ([]byte, error) {
	var buf bytes.Buffer
	for _, c := range chain {
		if err := pem.Encode(&buf, &pem.Block{Type: pemCertificate, Bytes: c.Raw}); err != nil {
			return nil, err
		}
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("p12: encode the key: %w", err)
	}
	defer clear(der)
	if err := pem.Encode(&buf, &pem.Block{Type: pemPrivateKey, Bytes: der}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// LoadPEM parses a PEM bundle: the certificate chain and one unencrypted
// PKCS#8 private key, in any order. Text between blocks is ignored. It
// checks the certificate against now, as Load does.
func LoadPEM(data []byte, now time.Time) (*Identity, error) {
	var (
		certs []*x509.Certificate
		key   any
		keys  int
	)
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
				return nil, fmt.Errorf("%w: certificate: %v", ErrUnsupported, err)
			}
			certs = append(certs, c)
		case pemPrivateKey:
			keys++
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("%w: private key is not PKCS#8", ErrUnsupported)
			}
			key = k
		default:
			return nil, fmt.Errorf("%w: PEM block %q (want %s or %s)", ErrUnsupported, block.Type, pemCertificate, pemPrivateKey)
		}
	}
	switch {
	case len(certs) == 0:
		return nil, fmt.Errorf("%w: no certificate in the PEM bundle", ErrUnsupported)
	case keys == 0:
		return nil, ErrNoPrivateKey
	case keys > 1:
		return nil, fmt.Errorf("%w: %d private keys in the PEM bundle", ErrUnsupported, keys)
	}
	return identity(key, certs, now)
}
