// Package testpki issues the test certificates of the fake AEAT: a CA, a
// server certificate for the loopback names, and client certificates shaped
// like the FNMT ones. Everything is generated in memory and is fictitious.
package testpki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"sync/atomic"
	"time"

	"software.sslmate.com/src/go-pkcs12"
)

// Names used by the test PKI.
const (
	CAName         = "AC PRUEBAS FAKE AEAT"
	ServerName     = "fake-aeat"
	LoopbackDNS    = "localhost"
	SerialPrefix   = "IDCES-"
	TestPassword   = "prueba-fake-aeat" // fixed test password of the .p12 files
	rsaBits        = 2048
	caValidity     = 10 * 365 * 24 * time.Hour
	leafValidity   = 2 * 365 * 24 * time.Hour
	clockTolerance = time.Hour
)

// LoopbackIPs are the addresses in the server certificate.
var LoopbackIPs = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}

// KeyType is the kind of key of a client certificate.
type KeyType string

const (
	RSA   KeyType = "rsa"
	ECDSA KeyType = "ecdsa"
)

// PKI is a test certificate authority.
type PKI struct {
	CA     *x509.Certificate
	caKey  crypto.Signer
	serial atomic.Int64
}

// New creates a CA valid around now.
func New(now time.Time) (*PKI, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	p := &PKI{caKey: key}
	tmpl := &x509.Certificate{
		SerialNumber:          p.nextSerial(),
		Subject:               pkix.Name{CommonName: CAName, Organization: []string{"PRUEBAS"}, Country: []string{"ES"}},
		NotBefore:             now.Add(-clockTolerance),
		NotAfter:              now.Add(caValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	if p.CA, err = x509.ParseCertificate(der); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *PKI) nextSerial() *big.Int { return big.NewInt(p.serial.Add(1)) }

// CAPEM returns the CA certificate in PEM.
func (p *PKI) CAPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.CA.Raw})
}

// Pool returns a pool with the CA.
func (p *PKI) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(p.CA)
	return pool
}

// ServerCertificate issues a server certificate for 127.0.0.1, ::1 and
// localhost.
func (p *PKI) ServerCertificate(now time.Time) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: p.nextSerial(),
		Subject:      pkix.Name{CommonName: ServerName},
		DNSNames:     []string{LoopbackDNS},
		IPAddresses:  LoopbackIPs,
		NotBefore:    now.Add(-clockTolerance),
		NotAfter:     now.Add(leafValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.CA, key.Public(), p.caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der, p.CA.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

// ClientOptions describe a client certificate.
type ClientOptions struct {
	NIF       string
	GivenName string // "JUAN"
	Surname   string // "ESPAÑOL ESPAÑOL"
	Key       KeyType
	NotBefore time.Time
	NotAfter  time.Time
}

// Client is an issued client certificate with its key.
type Client struct {
	NIF  string
	Cert *x509.Certificate
	Key  crypto.Signer
	CA   *x509.Certificate
}

// Chain returns the client certificate and its CA.
func (c *Client) Chain() []*x509.Certificate { return []*x509.Certificate{c.Cert, c.CA} }

// TLSCertificate returns the certificate for a tls.Config.
func (c *Client) TLSCertificate() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{c.Cert.Raw, c.CA.Raw}, PrivateKey: c.Key, Leaf: c.Cert}
}

// Encoding names a PKCS#12 encoder of go-pkcs12.
type Encoding string

const (
	Modern    Encoding = "modern"     // AES-256 and PBKDF2
	LegacyRC2 Encoding = "legacy-rc2" // RC2-40 certificates, 3DES key
	LegacyDES Encoding = "legacy-des" // 3DES
)

func (e Encoding) encoder() (*pkcs12.Encoder, error) {
	switch e {
	case Modern:
		return pkcs12.Modern2023, nil
	case LegacyRC2:
		return pkcs12.LegacyRC2, nil
	case LegacyDES:
		return pkcs12.LegacyDES, nil
	}
	return nil, fmt.Errorf("testpki: unknown encoding %q", e)
}

// PKCS12 encodes the key, the certificate and the CA as a .p12 file.
func (c *Client) PKCS12(e Encoding, password string) ([]byte, error) {
	enc, err := e.encoder()
	if err != nil {
		return nil, err
	}
	return enc.Encode(c.Key, c.Cert, []*x509.Certificate{c.CA}, password)
}

// Issue creates a client certificate shaped like an FNMT citizen one:
// subject SERIALNUMBER=IDCES-<NIF>, CN "<SURNAME> <NAME> - <NIF>".
func (p *PKI) Issue(o ClientOptions) (*Client, error) {
	var key crypto.Signer
	var err error
	switch o.Key {
	case RSA:
		key, err = rsa.GenerateKey(rand.Reader, rsaBits)
	case ECDSA:
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		return nil, fmt.Errorf("testpki: unknown key type %q", o.Key)
	}
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: p.nextSerial(),
		Subject: pkix.Name{
			CommonName:   fmt.Sprintf("%s %s - %s", o.Surname, o.GivenName, o.NIF),
			SerialNumber: SerialPrefix + o.NIF,
			Country:      []string{"ES"},
			ExtraNames: []pkix.AttributeTypeAndValue{
				{Type: oidGivenName, Value: o.GivenName},
				{Type: oidSurname, Value: o.Surname},
			},
		},
		NotBefore:   o.NotBefore,
		NotAfter:    o.NotAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.CA, key.Public(), p.caKey)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Client{NIF: o.NIF, Cert: cert, Key: key, CA: p.CA}, nil
}

var (
	oidGivenName = asn1.ObjectIdentifier{2, 5, 4, 42}
	oidSurname   = asn1.ObjectIdentifier{2, 5, 4, 4}
)
