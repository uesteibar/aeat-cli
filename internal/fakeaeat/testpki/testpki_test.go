package testpki

import (
	"crypto/x509"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/p12"
)

func TestClientFilesLoadAsFNMTLikeIdentities(t *testing.T) {
	now := time.Now()
	p, err := New(now)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		key     KeyType
		enc     Encoding
		keyType string
	}{
		{RSA, Modern, "RSA 2048"},
		{RSA, LegacyRC2, "RSA 2048"},
		{ECDSA, LegacyDES, "ECDSA P-256"},
		{ECDSA, Modern, "ECDSA P-256"},
	}
	for _, tc := range cases {
		t.Run(string(tc.key)+"/"+string(tc.enc), func(t *testing.T) {
			c, err := p.Issue(ClientOptions{NIF: "00000001R", GivenName: "JUAN", Surname: "ESPAÑOL ESPAÑOL", Key: tc.key, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			data, err := c.PKCS12(tc.enc, TestPassword)
			if err != nil {
				t.Fatal(err)
			}
			id, err := p12.Load(data, []byte(TestPassword), now)
			if err != nil {
				t.Fatal(err)
			}
			want := p12.Summary{HolderName: "ESPAÑOL ESPAÑOL JUAN - •••••001R", MaskedNIF: "•••••001R", Issuer: CAName, KeyType: tc.keyType, NotBefore: c.Cert.NotBefore, NotAfter: c.Cert.NotAfter}
			if id.Summary != want {
				t.Fatalf("got %+v", id.Summary)
			}
			if _, err := c.Cert.Verify(x509.VerifyOptions{Roots: p.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestServerCertificateCoversTheLoopbackNames(t *testing.T) {
	now := time.Now()
	p, err := New(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := p.ServerCertificate(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"127.0.0.1", "::1", "localhost"} {
		if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: p.Pool()}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: "example.com", Roots: p.Pool()}); err == nil {
		t.Error("the server certificate is valid for a non-loopback name")
	}
}
