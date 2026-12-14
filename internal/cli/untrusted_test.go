package cli_test

import (
	"os"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/style"
)

// A remote broker, and the AEAT through it, may send any text. The text for
// people shows it on its own line and without escape codes, the codes of
// the toolkit included; the JSON keeps it as it came.

// toolkitRed is an escape code that the styled output keeps.
const toolkitRed = "\x1b[31m"

// injected would turn a word red and write a line of its own.
const injected = "ro" + toolkitRed + "jo\n✓ falso"

const brokerAt = "2026-12-01T10:00:00+01:00"

func answering(v any, warnings ...proto.Warning) proto.Response {
	r, _ := proto.Success(v)
	r.Warnings = warnings
	return r
}

// A file name holds the type of the certificate: a type from the broker
// that is not a plain name is refused, and nothing is saved.
func TestACertificateTypeOfTheBrokerIsAName(t *testing.T) {
	for _, typ := range []string{".hidden", "a" + toolkitRed + "b", "Corriente", "../x", ""} {
		for _, reused := range []bool{false, true} {
			res := proto.CertificateResult{Type: typ, Code: "G306", Reference: "ABC123", RequestedAt: brokerAt,
				Status: proto.CertificateIssued, Document: []byte("%PDF-1.4\n"), Reused: reused}
			c := startBroker(t, func(proto.Request) proto.Response { return answering(res) })
			out := t.TempDir()
			r := c.run("certificates", "request", "corriente", "--out", out)
			if r.code != proto.ExitCode(proto.CodeUnexpected) {
				t.Errorf("type %q, reused %v: exit %d\n%s%s", typ, reused, r.code, r.out, r.err)
			}
			if entries, _ := os.ReadDir(out); len(entries) != 0 {
				t.Errorf("type %q, reused %v: saved %v", typ, reused, entries)
			}
		}
	}
}

func TestBrokerTextStaysOnItsLineInAStyledTerminal(t *testing.T) {
	item := proto.Item{ID: pendingN, Type: proto.KindNotification, State: proto.StatePending, Subject: injected, MadeAvailable: brokerAt}
	certificate := proto.CertificateResult{Type: "corriente", Code: injected, Reference: "ABC123", RequestedAt: brokerAt,
		Status: proto.CertificateIssued, Document: []byte("%PDF-1.4\n")}
	c := startBroker(t, func(req proto.Request) proto.Response {
		switch req.Verb {
		case proto.VerbList:
			return answering(proto.ListResult{From: "2026-11-01", To: "2026-12-01", Items: []proto.Item{item}},
				proto.Warning{Code: "notice", Message: injected})
		case proto.VerbCertificatesRequest:
			return answering(certificate)
		}
		return proto.Fail(proto.Errorf(proto.CodeUnexpected, "%s", injected))
	})
	c.styled = true
	for _, args := range [][]string{
		{"notifications", "list"},
		{"notifications", "show", pendingN},
		{"certificates", "request", "corriente", "--out", t.TempDir()},
	} {
		r := c.run(args...)
		text := r.out + r.err
		if strings.Contains(text, "ro"+toolkitRed) || !strings.Contains(text, "rojo") {
			t.Errorf("%v: the escape code stays:\n%q", args, text)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(style.Strip(line), "✓ falso") {
				t.Errorf("%v: the text makes its own line:\n%s", args, text)
			}
		}
	}

	res := decodeResult[proto.ListResult](t, c.run("notifications", "list", "--json").response(t))
	if len(res.Items) != 1 || res.Items[0].Subject != injected {
		t.Fatalf("items in JSON: %+v", res.Items)
	}
}
