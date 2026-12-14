package p12

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Fictitious test identity. The password is a test value, not a secret.
const (
	testNIF      = "00000001R"
	testMasked   = "•••••001R"
	testHolder   = "ESPAÑOL ESPAÑOL JUAN - " + testNIF
	testShown    = "ESPAÑOL ESPAÑOL JUAN - " + testMasked // the holder name, as Summary gives it
	testIssuer   = "AC PRUEBAS AEAT-CLI"
	testPassword = "contraseña de prueba"
)

var (
	testNow    = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	validFrom  = testNow.AddDate(-1, 0, 0)
	validUntil = testNow.AddDate(1, 0, 0)
)

type testPKI struct {
	dir    string
	caCert *x509.Certificate
	caKey  crypto.Signer
	caPEM  string
}

var (
	rsaKeyOnce sync.Once
	rsaKey     *rsa.PrivateKey
)

func sharedRSAKey(t *testing.T) *rsa.PrivateKey {
	rsaKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		rsaKey = k
	})
	return rsaKey
}

func needOpenSSL(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not found: the generated PKCS#12 vectors need it")
	}
}

func newPKI(t *testing.T) *testPKI {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: testIssuer, Organization: []string{"PRUEBAS"}},
		NotBefore:             validFrom.AddDate(-1, 0, 0),
		NotAfter:              validUntil.AddDate(1, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	p := &testPKI{dir: t.TempDir(), caCert: cert, caKey: key}
	p.caPEM = p.write(t, "ca.pem", "CERTIFICATE", der)
	return p
}

func (p *testPKI) write(t *testing.T, name, typ string, der []byte) string {
	t.Helper()
	path := filepath.Join(p.dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// leaf issues an FNMT-like certificate for key and writes key and cert.
func (p *testPKI) leaf(t *testing.T, name string, key crypto.Signer, notBefore, notAfter time.Time) (keyPath, certPath string, cert *x509.Certificate) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: testHolder, SerialNumber: "IDCES-" + testNIF, Country: []string{"ES"}},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.caCert, key.Public(), p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ = x509.ParseCertificate(der)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return p.write(t, name+".key", "PRIVATE KEY", pkcs8), p.write(t, name+".crt", "CERTIFICATE", der), cert
}

// export runs openssl pkcs12 -export and returns the file.
func (p *testPKI) export(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	pass := filepath.Join(p.dir, "pass.txt")
	if err := os.WriteFile(pass, []byte(testPassword), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(p.dir, name+".p12")
	full := append([]string{"pkcs12", "-export", "-passout", "file:" + pass, "-out", out}, args...)
	cmd := exec.Command("openssl", full...)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl %s: %v\n%s", strings.Join(args, " "), err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func ecKey(t *testing.T) *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// assertUsable checks the identity against its certificate and signs with it.
func assertUsable(t *testing.T, id *Identity, leaf *x509.Certificate, keyType string) {
	t.Helper()
	if !id.Leaf().Equal(leaf) {
		t.Fatal("leaf is not the holder certificate")
	}
	if len(id.Chain) != 2 || id.Chain[1].Subject.CommonName != testIssuer {
		t.Fatalf("chain: got %d certificates", len(id.Chain))
	}
	want := Summary{HolderName: testShown, MaskedNIF: testMasked, Issuer: testIssuer, KeyType: keyType, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter}
	if id.Summary != want {
		t.Fatalf("summary:\n got %+v\nwant %+v", id.Summary, want)
	}
	digest := sha256.Sum256([]byte("mensaje"))
	sig, err := id.Signer.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignature(signatureAlgorithm(leaf), []byte("mensaje"), sig); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}
}

func signatureAlgorithm(c *x509.Certificate) x509.SignatureAlgorithm {
	if c.PublicKeyAlgorithm == x509.RSA {
		return x509.SHA256WithRSA
	}
	return x509.ECDSAWithSHA256
}

func TestLoadOpenSSLVectors(t *testing.T) {
	needOpenSSL(t)
	p := newPKI(t)
	rsaKeyPath, rsaCertPath, rsaLeaf := p.leaf(t, "rsa", sharedRSAKey(t), validFrom, validUntil)
	ecKeyPath, ecCertPath, ecLeaf := p.leaf(t, "ec", ecKey(t), validFrom, validUntil)
	cases := []struct {
		name    string
		key     string
		cert    string
		leaf    *x509.Certificate
		keyType string
		args    []string
	}{
		{"RSA 3DES", rsaKeyPath, rsaCertPath, rsaLeaf, "RSA 2048", []string{"-keypbe", "PBE-SHA1-3DES", "-certpbe", "PBE-SHA1-3DES", "-macalg", "sha1"}},
		{"RSA RC2-40", rsaKeyPath, rsaCertPath, rsaLeaf, "RSA 2048", []string{"-legacy", "-keypbe", "PBE-SHA1-3DES", "-certpbe", "PBE-SHA1-RC2-40", "-macalg", "sha1"}},
		{"RSA AES-256", rsaKeyPath, rsaCertPath, rsaLeaf, "RSA 2048", []string{"-keypbe", "AES-256-CBC", "-certpbe", "AES-256-CBC", "-macalg", "sha256"}},
		{"ECDSA P-256", ecKeyPath, ecCertPath, ecLeaf, "ECDSA P-256", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"-inkey", tc.key, "-in", tc.cert, "-certfile", p.caPEM}, tc.args...)
			data := p.export(t, "out", args...)
			id, err := Load(data, []byte(testPassword), testNow)
			if err != nil {
				t.Fatal(err)
			}
			assertUsable(t, id, tc.leaf, tc.keyType)
		})
	}
}

func TestLoadBER(t *testing.T) {
	needOpenSSL(t)
	p := newPKI(t)
	keyPath, certPath, leaf := p.leaf(t, "ec", ecKey(t), validFrom, validUntil)
	for _, mac := range []string{"sha1", "sha256", "sha512"} {
		t.Run(mac, func(t *testing.T) {
			der := p.export(t, "out", "-inkey", keyPath, "-in", certPath, "-certfile", p.caPEM, "-macalg", mac)
			ber := toBER(t, der, []byte(testPassword))
			if bytes.Equal(ber, der) {
				t.Fatal("the BER variant equals the DER file")
			}
			id, err := Load(ber, []byte(testPassword), testNow)
			if err != nil {
				t.Fatal(err)
			}
			assertUsable(t, id, leaf, "ECDSA P-256")
			if _, err := Load(ber, []byte("otra"), testNow); !errors.Is(err, ErrWrongPassword) {
				t.Fatalf("wrong password on BER: got %v", err)
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	needOpenSSL(t)
	p := newPKI(t)
	keyPath, certPath, _ := p.leaf(t, "ok", ecKey(t), validFrom, validUntil)
	good := p.export(t, "ok", "-inkey", keyPath, "-in", certPath)

	t.Run("wrong password", func(t *testing.T) {
		if _, err := Load(good, []byte("otra"), testNow); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("wrong password legacy", func(t *testing.T) {
		data := p.export(t, "legacy", "-inkey", keyPath, "-in", certPath, "-legacy")
		if _, err := Load(data, []byte("otra"), testNow); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no private key", func(t *testing.T) {
		data := p.export(t, "nokey", "-nokeys", "-in", certPath)
		if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrNoPrivateKey) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("expired", func(t *testing.T) {
		k, c, leaf := p.leaf(t, "expired", ecKey(t), validFrom.AddDate(-3, 0, 0), testNow.Add(-time.Hour))
		data := p.export(t, "expired", "-inkey", k, "-in", c)
		_, err := Load(data, []byte(testPassword), testNow)
		var ve *ValidityError
		if !errors.Is(err, ErrExpired) || !errors.As(err, &ve) {
			t.Fatalf("got %v", err)
		}
		if ve.Summary.MaskedNIF != testMasked || !ve.Summary.NotAfter.Equal(leaf.NotAfter) {
			t.Fatalf("summary: %+v", ve.Summary)
		}
		if strings.Contains(err.Error(), testNIF) {
			t.Fatal("the error shows the full NIF")
		}
	})
	t.Run("not valid yet", func(t *testing.T) {
		k, c, _ := p.leaf(t, "future", ecKey(t), testNow.Add(time.Hour), validUntil)
		data := p.export(t, "future", "-inkey", k, "-in", c)
		if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrNotYetValid) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("short RSA key", func(t *testing.T) {
		small, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			t.Fatal(err)
		}
		k, c, _ := p.leaf(t, "rsa1024", small, validFrom, validUntil)
		data := p.export(t, "rsa1024", "-inkey", k, "-in", c)
		if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("Ed25519 key", func(t *testing.T) {
		_, edKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		k, c, _ := p.leaf(t, "ed25519", edKey, validFrom, validUntil)
		data := p.export(t, "ed25519", "-inkey", k, "-in", c)
		if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not PKCS#12", func(t *testing.T) {
		for _, data := range [][]byte{nil, []byte("hola"), good[:len(good)/2]} {
			if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("got %v", err)
			}
		}
	})
}

func TestHolderNIF(t *testing.T) {
	cases := map[string]string{
		"IDCES-" + testNIF: testNIF,
		testNIF:            testNIF,
		"":                 "",
		"IDCES-123":        "",
	}
	for serial, want := range cases {
		c := &x509.Certificate{Subject: pkix.Name{SerialNumber: serial}}
		if got := HolderNIF(c); got != want {
			t.Errorf("HolderNIF(%q) = %q, want %q", serial, got, want)
		}
	}
}

func TestHolderName(t *testing.T) {
	attr := func(oid asn1.ObjectIdentifier, v string) pkix.AttributeTypeAndValue {
		return pkix.AttributeTypeAndValue{Type: oid, Value: v}
	}
	surname, given := asn1.ObjectIdentifier{2, 5, 4, 4}, asn1.ObjectIdentifier{2, 5, 4, 42}
	cases := []struct {
		name    string
		subject pkix.Name
		want    string
	}{
		{"surname and given name", pkix.Name{CommonName: "x", Names: []pkix.AttributeTypeAndValue{attr(given, "maría josé"), attr(surname, "Español Pérez")}}, "ESPAÑOL PÉREZ MARÍA JOSÉ"},
		{"common name before the NIF", pkix.Name{CommonName: "Español Pérez María - " + testNIF}, "ESPAÑOL PÉREZ MARÍA"},
		{"common name alone", pkix.Name{CommonName: "  Empresa  Ficticia SL "}, "EMPRESA FICTICIA SL"},
		{"nothing", pkix.Name{}, ""},
	}
	for _, c := range cases {
		if got := HolderName(&x509.Certificate{Subject: c.subject}); got != c.want {
			t.Errorf("%s: HolderName = %q, want %q", c.name, got, c.want)
		}
	}
}

// toBER rewrites a DER PKCS#12 file the way some tools write it: every
// constructed value with an indefinite length, octet strings in chunks, and
// a MAC computed over the BER AuthenticatedSafe.
func toBER(t *testing.T, der, password []byte) []byte {
	t.Helper()
	root, rest, err := parseNode(der, 0)
	if err != nil || len(rest) != 0 || !dataContent(root.children[1]) {
		t.Fatal("not a PKCS#12 file")
	}
	inner := root.children[1].children[1].children[0].content
	innerNode, _, err := parseNode(inner, 0)
	if err != nil {
		t.Fatal(err)
	}
	innerBER := berEncode(innerNode, nil, 0)

	var mac macData
	macDER, err := root.children[2].der(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := asn1.Unmarshal(macDER, &mac); err != nil {
		t.Fatal(err)
	}
	h, ok := lookupMacHash(mac.Mac.Algorithm.Algorithm)
	if !ok {
		t.Fatal("MAC algorithm")
	}
	pw := bmpPassword(password)
	mac.Mac.Digest = computeMAC(h, mac.MacSalt, pw, mac.Iterations, innerBER)
	if macDER, err = asn1.Marshal(mac); err != nil {
		t.Fatal(err)
	}

	version, _ := root.children[0].der(0)
	oid, _ := root.children[1].children[0].der(0)
	octets := indefinite(classUniversal, tagOctetString, chunks(innerBER))
	authSafe := indefinite(classUniversal, tagSequence, append(oid, indefinite(classContext, 0, octets)...))
	body := append(append(version, authSafe...), macDER...)
	return indefinite(classUniversal, tagSequence, body)
}

func indefinite(class, number int, body []byte) []byte {
	first := byte(class<<6) | 0x20 | byte(number)
	out := append([]byte{first, 0x80}, body...)
	return append(out, 0, 0)
}

// chunks splits b into primitive octet strings of at most 16 bytes.
func chunks(b []byte) []byte {
	var out []byte
	for len(b) > 0 {
		n := min(16, len(b))
		out = append(out, encodePrimitive(classUniversal, tagOctetString, b[:n])...)
		b = b[n:]
	}
	return out
}

func berEncode(n *node, parent *node, i int) []byte {
	switch {
	case parent != nil && n.is(classContext, 0) && !n.constructed && isEncryptedContentPrimitive(parent, i):
		return indefinite(classContext, 0, chunks(n.content))
	case !n.constructed && n.is(classUniversal, tagOctetString) && len(n.content) > 16:
		return indefinite(classUniversal, tagOctetString, chunks(n.content))
	case !n.constructed:
		return encodePrimitive(n.class, n.number, n.content)
	}
	var body []byte
	for j, c := range n.children {
		body = append(body, berEncode(c, n, j)...)
	}
	return indefinite(n.class, n.number, body)
}

// isEncryptedContentPrimitive is encryptedContent for the DER form.
func isEncryptedContentPrimitive(parent *node, i int) bool {
	c := parent.children
	return i == 2 && len(c) == 3 && parent.is(classUniversal, tagSequence) &&
		c[0].is(classUniversal, tagOID) && c[1].is(classUniversal, tagSequence)
}

func TestLoadFNMTVectors(t *testing.T) {
	root := filepath.Join("..", "..", ".dev", "vectors")
	if _, err := os.Stat(root); err != nil {
		t.Skip("FNMT vectors not found: run just vectors")
	}
	type result struct{ ok, expired int }
	got := map[string]*result{"RSA": {}, "ECDSA": {}}
	tried, ber := 0, 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		if d.IsDir() || (ext != ".p12" && ext != ".pfx") {
			return nil
		}
		password, found := fnmtPassword(t, filepath.Dir(path), d.Name())
		if !found {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tried++
		if n, _, err := parseNode(data, 0); err == nil {
			if d, err := n.der(0); err == nil && !bytes.Equal(d, data) {
				ber++
			}
		}
		id, err := Load(data, password, testNow)
		var ve *ValidityError
		switch {
		case err == nil:
			got[strings.Fields(id.Summary.KeyType)[0]].ok++
		case errors.As(err, &ve):
			got[strings.Fields(ve.Summary.KeyType)[0]].expired++
		default:
			t.Errorf("vector %d (%s key file): %v", tried, ext, err)
			return nil
		}
		if _, err := Load(data, append(password, 'x'), testNow); !errors.Is(err, ErrWrongPassword) {
			t.Errorf("vector %d: wrong password gave %v", tried, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("FNMT vectors: %d with a known password, %d in BER; RSA %d valid %d out of date; ECDSA %d valid %d out of date",
		tried, ber, got["RSA"].ok, got["RSA"].expired, got["ECDSA"].ok, got["ECDSA"].expired)
	if got["RSA"].ok+got["RSA"].expired == 0 || got["ECDSA"].ok+got["ECDSA"].expired == 0 {
		t.Fatal("expected RSA and ECDSA vectors")
	}
}

// fnmtPassword finds the password of file in the password lists of dir. Each
// list has one line per file: the file name, then the password as the last
// word. The password is never printed.
func fnmtPassword(t *testing.T, dir, file string) ([]byte, bool) {
	t.Helper()
	lists, _ := filepath.Glob(filepath.Join(dir, "[Pp]assword*.txt"))
	for _, list := range lists {
		f, err := os.Open(list)
		if err != nil {
			t.Fatal(err)
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			line := s.Text()
			i := strings.Index(line, file)
			if i < 0 {
				continue
			}
			words := strings.Fields(line[i+len(file):])
			if len(words) == 0 {
				continue
			}
			f.Close()
			return []byte(words[len(words)-1]), true
		}
		f.Close()
	}
	return nil, false
}

// A file says how many MAC iterations it wants: past the cap it is refused
// before any of them runs, in DER and in BER.
func TestLoadRefusesTooManyMacIterations(t *testing.T) {
	needOpenSSL(t)
	p := newPKI(t)
	keyPath, certPath, _ := p.leaf(t, "ok", ecKey(t), validFrom, validUntil)
	var pfx pfxPDU
	if _, err := asn1.Unmarshal(p.export(t, "ok", "-inkey", keyPath, "-in", certPath), &pfx); err != nil {
		t.Fatal(err)
	}
	pfx.MacData.Iterations = maxMacIterations + 1
	der, err := asn1.Marshal(pfx)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"DER": der, "BER": toBER(t, der, []byte(testPassword))} {
		if _, err := Load(data, []byte(testPassword), testNow); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// A length of four bytes does not fit an int of 32 bits when its top bit
// is set: it is refused as any length past the input.
func TestParseNodeRefusesALengthPastTheInput(t *testing.T) {
	for _, b := range [][]byte{
		{0x04, 0x84, 0x80, 0x00, 0x00, 0x01, 0xaa},
		{0x04, 0x84, 0xff, 0xff, 0xff, 0xff, 0xaa},
		{0x04, 0x82, 0x01, 0x00, 0xaa},
	} {
		if _, _, err := parseNode(b, 0); !errors.Is(err, errBER) {
			t.Errorf("% x: got %v", b, err)
		}
	}
}
