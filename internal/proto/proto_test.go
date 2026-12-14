package proto

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestReadRequestAcceptsAKnownVersion(t *testing.T) {
	req, err := ReadRequest(strings.NewReader(`{"v":1,"verb":"notifications.show","args":{"id":"0000000000001"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var args ItemArgs
	if err := req.DecodeArgs(&args); err != nil {
		t.Fatal(err)
	}
	if req.Verb != VerbShow || args.ID != "0000000000001" {
		t.Fatalf("got %+v %+v", req, args)
	}
}

func TestReadRequestRefusesBadInput(t *testing.T) {
	cases := map[string]string{
		"unknown field":   `{"v":1,"verb":"status","extra":true}`,
		"no verb":         `{"v":1}`,
		"future version":  `{"v":2,"verb":"status"}`,
		"no version":      `{"verb":"status"}`,
		"trailing data":   `{"v":1,"verb":"status"} {"v":1,"verb":"status"}`,
		"not json":        `hello`,
		"too large":       `{"v":1,"verb":"status","args":{"id":"` + strings.Repeat("1", MaxRequestBytes) + `"}}`,
		"args not object": `{"v":1,"verb":"status","args":[1]}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ReadRequest(strings.NewReader(in))
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("got %v, want a protocol error", err)
			}
			want := CodeInvalidArgument
			if name == "future version" || name == "no version" {
				want = CodeUnsupportedVersion
			}
			if e.Code != want {
				t.Fatalf("code %q, want %q", e.Code, want)
			}
		})
	}
}

func TestDecodeArgsRefusesUnknownFields(t *testing.T) {
	req := Request{V: Version, Verb: VerbList, Args: json.RawMessage(`{"pending":true,"limit":3}`)}
	var args ListArgs
	err := req.DecodeArgs(&args)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeInvalidArgument {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeArgsAcceptsNoArgs(t *testing.T) {
	var args ListArgs
	if err := (Request{V: Version, Verb: VerbList}).DecodeArgs(&args); err != nil {
		t.Fatal(err)
	}
}

func TestResponseRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteResponse(&buf, Fail(&Error{Code: CodeNotOpened, Message: "m", ID: "0000000000001", Comparecer: "off"})); err != nil {
		t.Fatal(err)
	}
	resp, err := ReadResponse(&buf, MaxResponseBytes)
	if err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Error.Code != CodeNotOpened || resp.Error.ID != "0000000000001" {
		t.Fatalf("got %+v", resp)
	}

	ok, err := Success(StatusResult{Environment: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	WriteResponse(&buf, ok)
	resp, err = ReadResponse(&buf, MaxResponseBytes)
	if err != nil {
		t.Fatal(err)
	}
	var st StatusResult
	if err := json.Unmarshal(resp.Result, &st); err != nil || !resp.OK || st.Environment != "dev" {
		t.Fatalf("got %+v %+v %v", resp, st, err)
	}
}

func TestReadResponseRefusesAnotherVersion(t *testing.T) {
	_, err := ReadResponse(strings.NewReader(`{"v":9,"ok":true}`), MaxResponseBytes)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnsupportedVersion {
		t.Fatalf("got %v", err)
	}
}

func TestExitCodesSeparateTheClassesOfError(t *testing.T) {
	cases := map[string]int{
		CodeInvalidArgument:    ExitUsage,
		CodeUnsupportedVersion: ExitUsage,
		CodeNotCaller:          ExitDenied,
		CodeSessionNeedsGroup:  ExitDenied,
		CodeComparecerOff:      ExitDenied,
		CodeNotOpened:          ExitDenied,
		CodeAlreadyOpened:      ExitDenied,
		CodeRateLimited:        ExitDenied,
		CodeNotFound:           ExitNotFound,
		CodeBrokerDown:         ExitBroker,
		CodeNotSetUp:           ExitBroker,
		CodeBrokerUntrusted:    ExitBroker,
		CodeAEATError:          ExitAEAT,
		CodeAEATUnreachable:    ExitAEAT,
		CodeCertRejected:       ExitAEAT,
		CodeInternal:           ExitInternal,
		"something_new":        ExitInternal,
		// The AEAT answered, but not with what was asked.
		CodeCensusNameMismatch: ExitAEAT,
		CodeModelNotSupported:  ExitAEAT,
		CodeUnexpected:         ExitAEAT,
		// The broker refused before any call.
		CodeNotInPreproduction: ExitDenied,
		CodeNotAllowed:         ExitDenied,
	}
	for code, want := range cases {
		if got := ExitCode(code); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", code, got, want)
		}
	}
}

func fp(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func TestEnrollmentCodeDependsOnEveryInput(t *testing.T) {
	code := EnrollmentCode(fp("caller"), fp("broker"), fp("agent nonce"), fp("broker nonce"))
	if !regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`).MatchString(code) {
		t.Fatalf("code %q has the wrong form", code)
	}
	if again := EnrollmentCode(fp("caller"), fp("broker"), fp("agent nonce"), fp("broker nonce")); again != code {
		t.Fatalf("not deterministic: %q then %q", code, again)
	}
	for name, other := range map[string]string{
		"another broker key":            EnrollmentCode(fp("caller"), fp("man in the middle"), fp("agent nonce"), fp("broker nonce")),
		"another caller key":            EnrollmentCode(fp("man in the middle"), fp("broker"), fp("agent nonce"), fp("broker nonce")),
		"another agent nonce":           EnrollmentCode(fp("caller"), fp("broker"), fp("other"), fp("broker nonce")),
		"another broker nonce":          EnrollmentCode(fp("caller"), fp("broker"), fp("agent nonce"), fp("other")),
		"the keys in the other order":   EnrollmentCode(fp("broker"), fp("caller"), fp("agent nonce"), fp("broker nonce")),
		"the nonces in the other order": EnrollmentCode(fp("caller"), fp("broker"), fp("broker nonce"), fp("agent nonce")),
	} {
		if other == code {
			t.Errorf("%s gives the same code", name)
		}
	}
}

func TestNonces(t *testing.T) {
	a, b := NewNonce(), NewNonce()
	if len(a) != NonceSize || bytes.Equal(a, b) {
		t.Fatalf("nonces %x and %x", a, b)
	}
	parsed, ok := ParseNonce(strings.ToUpper(EncodeNonce(a)))
	if !ok || !bytes.Equal(parsed, a) {
		t.Fatalf("parse: %x %t", parsed, ok)
	}
	for _, bad := range []string{"", "abc", EncodeNonce(a)[2:], EncodeNonce(a) + "00", strings.Repeat("g", 2*NonceSize)} {
		if _, ok := ParseNonce(bad); ok {
			t.Errorf("ParseNonce(%q) accepted", bad)
		}
	}
	if bytes.Equal(Commitment(a), Commitment(b)) || !bytes.Equal(Commitment(a), Commitment(bytes.Clone(a))) {
		t.Fatal("a commitment must bind exactly one nonce")
	}
}

// selfSigned makes a certificate for key, with serial as its serial number.
func selfSigned(t *testing.T, key *ecdsa.PrivateKey, serial int64) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: fmt.Sprintf("certificate %d", serial)},
		NotBefore:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(serial)),
		NotAfter:     time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A fingerprint names a key: a certificate made again for the same key
// keeps it, another key changes it.
func TestFingerprintIsOfThePublicKey(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first, renewed := selfSigned(t, key, 1), selfSigned(t, key, 2)
	if bytes.Equal(first.Raw, renewed.Raw) {
		t.Fatal("the two certificates are the same")
	}
	if !bytes.Equal(Fingerprint(first), Fingerprint(renewed)) {
		t.Fatal("a new certificate for the same key changed the fingerprint")
	}
	if bytes.Equal(Fingerprint(first), Fingerprint(selfSigned(t, other, 1))) {
		t.Fatal("two keys have the same fingerprint")
	}
}

func TestNormalizeCodeAcceptsWhatAPersonTypes(t *testing.T) {
	cases := map[string]string{
		"K7QF-2M9D":   "K7QF-2M9D",
		"k7qf2m9d":    "K7QF-2M9D",
		" k7qf-2m9d ": "K7QF-2M9D",
	}
	for in, want := range cases {
		got, ok := NormalizeCode(in)
		if !ok || got != want {
			t.Errorf("NormalizeCode(%q) = %q %t, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "K7QF-2M9", "K7QF-2M9DX", "K7QF_2M9D", "U7QF-2M9D"} {
		if _, ok := NormalizeCode(bad); ok {
			t.Errorf("NormalizeCode(%q) accepted", bad)
		}
	}
}

func TestFingerprintFormat(t *testing.T) {
	f := FormatFingerprint(fp("x"))
	if !regexp.MustCompile(`^SHA256:[0-9a-f]{64}$`).MatchString(f) {
		t.Fatalf("got %q", f)
	}
	raw, ok := ParseFingerprint(strings.ToUpper(f[:7]) + f[7:])
	if !ok || !bytes.Equal(raw, fp("x")) {
		t.Fatalf("parse failed: %x %t", raw, ok)
	}
	if _, ok := ParseFingerprint("SHA256:abc"); ok {
		t.Fatal("short fingerprint accepted")
	}
	if got := ShortFingerprint(f); got != "SHA256:"+f[7:11]+"…"+f[len(f)-4:] {
		t.Fatalf("short form %q", got)
	}
}
