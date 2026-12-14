// Package p12 loads a PKCS#12 file (.p12, .pfx) into a certificate chain and
// a crypto.Signer, with a summary that is safe to show: the NIF is masked.
//
// The password is used during Load only and is not kept. The PKCS#12 parser
// takes the password as a Go string, which cannot be wiped; that copy lives
// until the garbage collector frees it.
package p12

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"strings"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

var (
	ErrWrongPassword = errors.New("p12: wrong password")
	ErrNoPrivateKey  = errors.New("p12: the file has no private key")
	ErrExpired       = errors.New("p12: the certificate has expired")
	ErrNotYetValid   = errors.New("p12: the certificate is not valid yet")
	ErrUnsupported   = errors.New("p12: unsupported file")
)

// MinRSABits is the smallest RSA key accepted.
const MinRSABits = 2048

// Summary describes a certificate without secrets.
type Summary struct {
	HolderName string    // subject common name, with the NIF in it masked
	MaskedNIF  string    // "•••••999R", empty when the subject has no NIF
	Issuer     string    // issuer common name
	KeyType    string    // "RSA 2048", "ECDSA P-256"
	NotBefore  time.Time // start of validity
	NotAfter   time.Time // end of validity
}

// Identity is a loaded certificate with its key.
type Identity struct {
	Chain   []*x509.Certificate // leaf first
	Signer  crypto.Signer
	Summary Summary
}

// Leaf returns the holder's certificate.
func (id *Identity) Leaf() *x509.Certificate { return id.Chain[0] }

// ValidityError is ErrExpired or ErrNotYetValid with the summary, so the
// caller can show which certificate it was.
type ValidityError struct {
	Err     error
	Summary Summary
}

func (e *ValidityError) Error() string {
	return fmt.Sprintf("%v (valid %s to %s)", e.Err, e.Summary.NotBefore.Format(time.DateOnly), e.Summary.NotAfter.Format(time.DateOnly))
}

func (e *ValidityError) Unwrap() error { return e.Err }

// Load parses data with password and checks the certificate against now.
func Load(data, password []byte, now time.Time) (*Identity, error) {
	pfx, err := normalize(data, password)
	if err != nil {
		return nil, err
	}
	key, cert, cas, err := pkcs12.DecodeChain(pfx, string(password))
	if err != nil {
		return nil, mapError(err)
	}
	return identity(key, append([]*x509.Certificate{cert}, cas...), now)
}

// FromSigner builds the Identity of a key that is not in memory, such as
// one in a TPM. It checks the key and the certificate as Load does.
func FromSigner(signer crypto.Signer, certs []*x509.Certificate, now time.Time) (*Identity, error) {
	return identity(signer, certs, now)
}

// identity checks a key and its certificates and builds the Identity.
func identity(key any, certs []*x509.Certificate, now time.Time) (*Identity, error) {
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("%w: key of type %T", ErrUnsupported, key)
	}
	chain, err := orderChain(signer, certs)
	if err != nil {
		return nil, err
	}
	keyType, err := describeKey(signer)
	if err != nil {
		return nil, err
	}
	leaf := chain[0]
	sum := Summary{
		HolderName: leaf.Subject.CommonName,
		Issuer:     leaf.Issuer.CommonName,
		KeyType:    keyType,
		NotBefore:  leaf.NotBefore,
		NotAfter:   leaf.NotAfter,
	}
	if n := HolderNIF(leaf); n != "" {
		sum.MaskedNIF = nif.Mask(n)
		// FNMT names end with the NIF ("APELLIDO NOMBRE - 99999999R"):
		// the name is shown to callers, the full NIF never is.
		sum.HolderName = strings.ReplaceAll(sum.HolderName, n, sum.MaskedNIF)
	}
	if now.After(leaf.NotAfter) {
		return nil, &ValidityError{ErrExpired, sum}
	}
	if now.Before(leaf.NotBefore) {
		return nil, &ValidityError{ErrNotYetValid, sum}
	}
	return &Identity{Chain: chain, Signer: signer, Summary: sum}, nil
}

// HolderNIF returns the NIF in the subject serial number of an FNMT-style
// certificate ("IDCES-99999999R" or "99999999R"), or "" when there is none.
func HolderNIF(cert *x509.Certificate) string {
	s := cert.Subject.SerialNumber
	if i := strings.LastIndex(s, "-"); i >= 0 {
		s = s[i+1:]
	}
	if !nif.Valid(s) {
		return ""
	}
	return s
}

var (
	oidSurname   = asn1.ObjectIdentifier{2, 5, 4, 4}
	oidGivenName = asn1.ObjectIdentifier{2, 5, 4, 42}
)

// HolderName returns the holder's name as the census writes it: surnames,
// then name, in capitals. It takes the surname and given name attributes
// of the subject, or else the common name before " - ".
func HolderName(cert *x509.Certificate) string {
	var surname, given string
	for _, a := range cert.Subject.Names {
		v, _ := a.Value.(string)
		switch {
		case a.Type.Equal(oidSurname):
			surname = v
		case a.Type.Equal(oidGivenName):
			given = v
		}
	}
	name := surname + " " + given
	if strings.TrimSpace(surname) == "" || strings.TrimSpace(given) == "" {
		name, _, _ = strings.Cut(cert.Subject.CommonName, " - ")
	}
	return strings.ToUpper(strings.Join(strings.Fields(name), " "))
}

func mapError(err error) error {
	var ni pkcs12.NotImplementedError
	switch {
	case errors.Is(err, pkcs12.ErrIncorrectPassword), errors.Is(err, pkcs12.ErrDecryption):
		return ErrWrongPassword
	case strings.Contains(err.Error(), "private key missing"):
		return ErrNoPrivateKey
	case errors.As(err, &ni):
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	default:
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
}

// orderChain puts the certificate of the key first and keeps the others.
func orderChain(signer crypto.Signer, certs []*x509.Certificate) ([]*x509.Certificate, error) {
	pub, ok := signer.Public().(interface{ Equal(crypto.PublicKey) bool })
	if !ok {
		return nil, ErrUnsupported
	}
	for i, c := range certs {
		if pub.Equal(c.PublicKey) {
			out := []*x509.Certificate{c}
			out = append(out, certs[:i]...)
			return append(out, certs[i+1:]...), nil
		}
	}
	return nil, fmt.Errorf("%w: no certificate matches the private key", ErrUnsupported)
}

func describeKey(s crypto.Signer) (string, error) {
	switch k := s.Public().(type) {
	case *rsa.PublicKey:
		bits := k.N.BitLen()
		if bits < MinRSABits {
			return "", fmt.Errorf("%w: RSA key of %d bits", ErrUnsupported, bits)
		}
		return fmt.Sprintf("RSA %d", bits), nil
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256(), elliptic.P384(), elliptic.P521():
			return "ECDSA " + k.Curve.Params().Name, nil
		}
		return "", fmt.Errorf("%w: elliptic curve", ErrUnsupported)
	default:
		return "", fmt.Errorf("%w: key of type %T", ErrUnsupported, s)
	}
}

// pfxPDU is the outer PKCS#12 structure.
type pfxPDU struct {
	Version  int
	AuthSafe struct {
		ContentType asn1.ObjectIdentifier
		Content     asn1.RawValue `asn1:"tag:0,explicit,optional"`
	}
	MacData macData `asn1:"optional"`
}

// normalize returns a DER copy of a BER file. Because the MAC covers the
// encoded AuthenticatedSafe, it checks the MAC on the original bytes, then
// computes it again on the DER bytes. A DER file is returned as it is. A
// file of either kind that asks for more MAC iterations than the cap is
// refused before any of them runs.
func normalize(data, password []byte) ([]byte, error) {
	root, rest, err := parseNode(data, 0)
	if err != nil || len(rest) != 0 {
		return nil, fmt.Errorf("%w: not a PKCS#12 file", ErrUnsupported)
	}
	der, err := root.der(0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	var pfx pfxPDU
	if rest, err := asn1.Unmarshal(der, &pfx); err != nil || len(rest) != 0 {
		return nil, fmt.Errorf("%w: PFX structure", ErrUnsupported)
	}
	if pfx.MacData.Iterations > maxMacIterations {
		return nil, fmt.Errorf("%w: MAC iterations", ErrUnsupported)
	}
	if bytes.Equal(der, data) {
		return data, nil
	}
	original, err := authSafeBytes(root)
	if err != nil {
		return nil, err
	}
	if len(pfx.MacData.Mac.Algorithm.Algorithm) == 0 {
		return der, nil // no MAC: the parser accepts it only with an empty password
	}
	h, ok := lookupMacHash(pfx.MacData.Mac.Algorithm.Algorithm)
	if !ok || pfx.MacData.Iterations < 1 {
		return nil, fmt.Errorf("%w: MAC algorithm", ErrUnsupported)
	}
	var newContent []byte
	if _, err := asn1.Unmarshal(pfx.AuthSafe.Content.Bytes, &newContent); err != nil {
		return nil, fmt.Errorf("%w: AuthenticatedSafe", ErrUnsupported)
	}
	pw := bmpPassword(password)
	defer clear(pw)
	got := computeMAC(h, pfx.MacData.MacSalt, pw, pfx.MacData.Iterations, original)
	if !hmac.Equal(got, pfx.MacData.Mac.Digest) {
		return nil, ErrWrongPassword
	}
	pfx.MacData.Mac.Digest = computeMAC(h, pfx.MacData.MacSalt, pw, pfx.MacData.Iterations, newContent)
	out, err := asn1.Marshal(pfx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return out, nil
}

// authSafeBytes returns the original bytes of the AuthenticatedSafe: the
// content of the octet string inside PFX.authSafe, chunks joined.
func authSafeBytes(root *node) ([]byte, error) {
	if len(root.children) < 2 || !dataContent(root.children[1]) {
		return nil, fmt.Errorf("%w: PFX is not password-integrity data", ErrUnsupported)
	}
	return root.children[1].children[1].children[0].octets()
}
