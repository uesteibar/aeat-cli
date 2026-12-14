package selfsigned

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"testing"
	"time"
)

func TestGenerateMakesALoadableSelfSignedKey(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	bundle, err := Generate("broker", now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := Load(bundle)
	if err != nil {
		t.Fatal(err)
	}
	leaf := cert.Leaf
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		t.Fatalf("not self-signed: %v", err)
	}
	key, ok := cert.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		t.Fatalf("key %T", cert.PrivateKey)
	}
	if leaf.Subject.CommonName != "broker" || leaf.NotBefore.After(now) || leaf.NotAfter.Before(now.AddDate(9, 0, 0)) {
		t.Fatalf("certificate: %s %s..%s", leaf.Subject.CommonName, leaf.NotBefore, leaf.NotAfter)
	}

	other, err := Generate("broker", now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(other, bundle) {
		t.Fatal("two keys are the same")
	}
}

func TestLoadRefusesIncompleteBundles(t *testing.T) {
	bundle, err := Generate("caller", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Index(bundle, []byte("-----BEGIN PRIVATE KEY"))
	for name, data := range map[string][]byte{
		"no key":         bundle[:cut],
		"no certificate": bundle[cut:],
		"not PEM":        []byte("hello"),
	} {
		if _, err := Load(data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
