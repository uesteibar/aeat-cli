package keychain

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
)

func TestPasswordFromDependsOnPasswordAndSalt(t *testing.T) {
	a := PasswordFrom([]byte("correct horse battery"), []byte("salt-1"))
	if !bytes.Equal(a, PasswordFrom([]byte("correct horse battery"), []byte("salt-1"))) {
		t.Fatal("the same password and salt give another keychain password")
	}
	if bytes.Equal(a, PasswordFrom([]byte("correct horse battery"), []byte("salt-2"))) {
		t.Fatal("another salt gives the same keychain password")
	}
	if bytes.Equal(a, PasswordFrom([]byte("correct horse batterz"), []byte("salt-1"))) {
		t.Fatal("another password gives the same keychain password")
	}
	if bytes.Contains(a, []byte("horse")) {
		t.Fatal("the keychain password contains the password")
	}
}

func TestRandomPasswordsDiffer(t *testing.T) {
	a, err := RandomPassword()
	if err != nil {
		t.Fatal(err)
	}
	b, err := RandomPassword()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) || len(a) != 2*passwordBytes {
		t.Fatalf("passwords %d and %d bytes, equal %v", len(a), len(b), bytes.Equal(a, b))
	}
}

func TestResponseCarriesTheKindOfError(t *testing.T) {
	for _, want := range []error{ErrWrongPassword, ErrNotAuthorized, ErrUnsupported} {
		if got := failure(want).Err(); !errors.Is(got, want) {
			t.Errorf("failure(%v).Err() = %v", want, got)
		}
	}
	if err := failure(errors.New("boom")).Err(); err == nil || errors.Is(err, ErrWrongPassword) {
		t.Errorf("an other error comes back as %v", err)
	}
	if err := failure(nil).Err(); err != nil {
		t.Errorf("no error comes back as %v", err)
	}
}

func TestChainRoundTrip(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var chain []*x509.Certificate
	for i := range 2 {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: fmt.Sprint("cert ", i)}}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		chain = append(chain, c)
	}
	back, err := DecodeChain(EncodeChain(chain))
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || !back[0].Equal(chain[0]) || !back[1].Equal(chain[1]) {
		t.Fatalf("chain came back as %d certificates, in another order or changed", len(back))
	}
	if _, err := DecodeChain(nil); err == nil {
		t.Fatal("an empty chain decodes")
	}
}

func TestKeyPEMIsRSAOnly(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p, err := KeyPEM(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(p)
	if block == nil {
		t.Fatal("no PEM block")
	}
	back, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil || !back.Equal(rsaKey) {
		t.Fatalf("the PKCS #1 key does not come back: %v", err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := KeyPEM(ecKey); !errors.Is(err, ErrNotRSA) {
		t.Fatalf("an ECDSA key gives %v, want ErrNotRSA", err)
	}
}

func TestServeAnswersEachRequestInJSON(t *testing.T) {
	cases := []struct {
		name, in string
	}{
		{"not JSON", "op=check"},
		{"relative directory", `{"op":"check","dir":"db/aeat"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			if code := Serve(strings.NewReader(c.in), &out); code == 0 {
				t.Fatal("exit code 0 for a failed request")
			}
			var r Response
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatalf("the answer %q is not JSON: %v", out.String(), err)
			}
			if r.Err() == nil {
				t.Fatalf("the answer %q carries no error", out.String())
			}
		})
	}
}

func TestDoRefusesARelativeStateDirectory(t *testing.T) {
	r := Do(Request{Op: OpCheck, Dir: "var/db/aeat"})
	if r.Code != FailOther {
		t.Fatalf("code %q, want %q", r.Code, FailOther)
	}
}
