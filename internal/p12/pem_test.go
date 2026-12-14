package p12

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"testing"
	"time"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLoadPEMBundle(t *testing.T) {
	p := newPKI(t)
	keyPath, certPath, leaf := p.leaf(t, "ok", ecKey(t), validFrom, validUntil)
	ca := readFile(t, p.caPEM)

	orders := map[string][][]byte{
		"cert, chain, key":  {readFile(t, certPath), ca, readFile(t, keyPath)},
		"key first":         {readFile(t, keyPath), ca, readFile(t, certPath)},
		"with other blocks": {readFile(t, certPath), []byte("comentario\n"), ca, readFile(t, keyPath)},
	}
	for name, parts := range orders {
		t.Run(name, func(t *testing.T) {
			var bundle []byte
			for _, part := range parts {
				bundle = append(bundle, part...)
			}
			id, err := LoadPEM(bundle, testNow)
			if err != nil {
				t.Fatal(err)
			}
			assertUsable(t, id, leaf, "ECDSA P-256")
		})
	}
}

// The PEM bundle of a loaded identity is what the broker reads back from
// its credential.
func TestPEMOfAnIdentityLoadsAgain(t *testing.T) {
	p := newPKI(t)
	keyPath, certPath, leaf := p.leaf(t, "ok", ecKey(t), validFrom, validUntil)
	bundle := append(readFile(t, certPath), readFile(t, p.caPEM)...)
	id, err := LoadPEM(append(bundle, readFile(t, keyPath)...), testNow)
	if err != nil {
		t.Fatal(err)
	}
	data, err := id.PEM()
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadPEM(data, testNow)
	if err != nil {
		t.Fatal(err)
	}
	assertUsable(t, again, leaf, "ECDSA P-256")
	if len(again.Chain) != len(id.Chain) {
		t.Fatalf("chain of %d certificates, want %d", len(again.Chain), len(id.Chain))
	}
}

// opaqueSigner hides the type of its key, as a signer in a TPM does.
type opaqueSigner struct{ crypto.Signer }

// A key that stays in a TPM gives an identity like a key in memory does.
func TestIdentityOfASignerThatHidesItsKey(t *testing.T) {
	p := newPKI(t)
	key := ecKey(t)
	_, certPath, leaf := p.leaf(t, "ok", key, validFrom, validUntil)
	var certs []*x509.Certificate
	for _, path := range []string{p.caPEM, certPath} {
		block, _ := pem.Decode(readFile(t, path))
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		certs = append(certs, c)
	}
	id, err := FromSigner(opaqueSigner{key}, certs, testNow)
	if err != nil {
		t.Fatal(err)
	}
	assertUsable(t, id, leaf, "ECDSA P-256")
	if _, err := FromSigner(opaqueSigner{key}, certs, validUntil.Add(time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestLoadPEMErrors(t *testing.T) {
	p := newPKI(t)
	keyPath, certPath, _ := p.leaf(t, "ok", ecKey(t), validFrom, validUntil)
	otherKey, _, _ := p.leaf(t, "other", ecKey(t), validFrom, validUntil)
	cert := readFile(t, certPath)
	key := readFile(t, keyPath)

	rsaPKCS1 := func() []byte {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	}

	cases := []struct {
		name   string
		bundle []byte
		want   error
	}{
		{"no key", cert, ErrNoPrivateKey},
		{"no certificate", key, ErrUnsupported},
		{"key of another certificate", append(cert, readFile(t, otherKey)...), ErrUnsupported},
		{"two keys", append(append(cert, key...), key...), ErrUnsupported},
		{"key not PKCS#8", append(cert, rsaPKCS1()...), ErrUnsupported},
		{"not PEM", []byte("hola"), ErrUnsupported},
		{"empty", nil, ErrUnsupported},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := LoadPEM(c.bundle, testNow); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}

	t.Run("expired", func(t *testing.T) {
		k, c, _ := p.leaf(t, "expired", ecKey(t), validFrom.AddDate(-3, 0, 0), testNow.Add(-time.Hour))
		var ve *ValidityError
		_, err := LoadPEM(append(readFile(t, c), readFile(t, k)...), testNow)
		if !errors.Is(err, ErrExpired) || !errors.As(err, &ve) || ve.Summary.MaskedNIF != testMasked {
			t.Fatalf("got %v", err)
		}
	})
}
