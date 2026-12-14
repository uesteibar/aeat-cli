package cli_test

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const humanPassword = "correct horse battery staple"

// humanBroker answers like a broker that asks for a password at each use.
// It keeps a password for --remember until lock.
type humanBroker struct {
	mu   sync.Mutex
	reqs []proto.Request
	kept bool
	// refuse answers a request that has a password, when set.
	refuse *proto.Error
}

func (b *humanBroker) answer(req proto.Request) proto.Response {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reqs = append(b.reqs, req)
	ok := func(v any) proto.Response {
		r, _ := proto.Success(v)
		return r
	}
	switch req.Verb {
	case proto.VerbStatus:
		return ok(proto.StatusResult{Approval: proto.ApprovalHuman})
	case proto.VerbLock:
		was := b.kept
		b.kept = false
		return ok(proto.LockResult{Forgotten: was})
	}
	if b.refuse != nil && req.Approval != nil {
		return proto.Fail(b.refuse)
	}
	switch a := req.Approval; {
	case a == nil && !b.kept:
		return proto.Fail(proto.Errorf(proto.CodeApprovalRequired, "password needed"))
	case a != nil && a.Password != humanPassword:
		return proto.Fail(proto.Errorf(proto.CodeApprovalWrong, "wrong"))
	case a != nil && a.RememberSeconds > 0:
		b.kept = true
	}
	return ok(proto.ListResult{})
}

// approvals are the approvals of the requests so far, nil for none.
func (b *humanBroker) approvals() []*proto.Approval {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*proto.Approval
	for _, r := range b.reqs {
		out = append(out, r.Approval)
	}
	return out
}

// startHuman serves b on a socket and gives a caller that uses it.
func startHuman(t *testing.T) (*humanBroker, *caller) {
	t.Helper()
	b := &humanBroker{}
	return b, startBroker(t, b.answer)
}

// startBroker serves answer on a socket, one request per connection, and
// gives a caller that uses it.
func startBroker(t *testing.T, answer func(proto.Request) proto.Response) *caller {
	t.Helper()
	dir := shortDir(t)
	sock := filepath.Join(dir, "b.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			req, err := proto.ReadRequest(conn)
			if err == nil {
				proto.WriteResponse(conn, answer(req))
			}
			conn.Close()
		}
	}()
	cfg := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, client.BrokerFile), []byte("socket = \""+sock+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return callerOf(t, cfg)
}

// typed is a terminal on which the person types lines: one end of a
// socket pair, the lines already written at the other.
func typed(t *testing.T, lines ...string) func() (*os.File, error) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	term, person := os.NewFile(uintptr(fds[0]), "tty"), os.NewFile(uintptr(fds[1]), "person")
	t.Cleanup(func() { term.Close(); person.Close() })
	if _, err := person.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
	return func() (*os.File, error) { return term, nil }
}

func noTerminal() (*os.File, error) { return nil, errors.New("no terminal") }

// Without a terminal the CLI asks for nothing and says what to do.
func TestApprovalNeedsATerminal(t *testing.T) {
	b, c := startHuman(t)
	c.tty = noTerminal
	r := c.run("--lang", "en", "notifications", "list")
	wantExit(t, r, proto.ExitDenied)
	en := i18n.EN.T()
	if !strings.Contains(r.err, en.ApprovalNoTerminal) || !strings.Contains(r.err, en.ApprovalRunYourself) {
		t.Fatalf("stderr:\n%s", r.err)
	}
	if got := b.approvals(); len(got) != 1 || got[0] != nil {
		t.Fatalf("approvals sent: %v", got)
	}

	r = c.run("--json", "notifications", "list")
	wantExit(t, r, proto.ExitDenied)
	if resp := r.response(t); resp.Error == nil || resp.Error.Code != proto.CodeApprovalRequired {
		t.Fatalf("response: %+v", resp)
	}
}

// The CLI reads the password from the terminal once a run, and sends it
// in the request.
func TestApprovalReadsThePasswordFromTheTerminal(t *testing.T) {
	b, c := startHuman(t)
	c.tty = typed(t, humanPassword)
	wantExit(t, c.run("notifications", "list"), proto.ExitOK)
	got := b.approvals()
	if len(got) != 2 || got[0] != nil || got[1] == nil || got[1].Password != humanPassword || got[1].RememberSeconds != 0 {
		t.Fatalf("approvals sent: %+v", got)
	}

	c.tty = typed(t, "not the password")
	wantExit(t, c.run("--json", "notifications", "list"), proto.ExitDenied)
}

// --remember asks the broker to keep the password; lock forgets it.
func TestRememberAndLock(t *testing.T) {
	b, c := startHuman(t)
	c.tty = typed(t, humanPassword)
	wantExit(t, c.run("notifications", "list", "--remember", "30m"), proto.ExitOK)
	if a := b.approvals()[1]; a == nil || a.RememberSeconds != 1800 {
		t.Fatalf("approval: %+v", a)
	}
	c.tty = noTerminal
	wantExit(t, c.run("notifications", "list"), proto.ExitOK)

	r := c.run("--json", "lock")
	wantExit(t, r, proto.ExitOK)
	if got := decodeResult[proto.LockResult](t, r.response(t)); !got.Forgotten {
		t.Fatalf("lock: %+v", got)
	}
	wantExit(t, c.run("notifications", "list"), proto.ExitDenied)

	for _, bad := range []string{"2h", "0s", "soon"} {
		wantExit(t, c.run("notifications", "list", "--remember", bad), proto.ExitUsage)
	}
}

// An error of the broker that a person meets is said in the words of the
// catalog, in their language, and names the key of that broker: never its
// English text.
func TestABrokerErrorIsSaidInTheLanguageOfThePerson(t *testing.T) {
	es := i18n.ES.T()
	for _, tc := range []struct {
		name, code, detail, message, want string
	}{
		{"wrong password of a keychain", proto.CodeApprovalWrong, proto.DetailKeychain, "the keychain refused the password", es.ApprovalWrongKeychain},
		{"wrong password of a TPM", proto.CodeApprovalWrong, proto.DetailTPM, "the TPM refused the password", es.ApprovalWrong},
		{"a keychain that does not sign", proto.CodeInternal, proto.DetailKeychain, "the keychain did not sign", es.KeychainNotSigned},
		{"a TPM that does not sign", proto.CodeInternal, proto.DetailTPM, "the TPM did not sign", es.TPMNotSigned},
		{"a date after today", proto.CodeInvalidArgument, proto.DetailFutureDate, "to is after today", es.FutureDate},
		{"dates the wrong way round", proto.CodeInvalidArgument, proto.DetailDatesReversed, "to is before from", es.DatesReversed},
		{"a range too long", proto.CodeInvalidArgument, proto.DetailRangeTooLong, "the range spans 400 days", fmt.Sprintf(es.RangeTooLong, soap.MaxRangeDays)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, c := startHuman(t)
			b.refuse = &proto.Error{Code: tc.code, Detail: tc.detail, Message: tc.message}
			c.tty = typed(t, humanPassword)
			r := c.run("--lang", "es", "notifications", "list")
			if !strings.Contains(r.err, tc.want) || strings.Contains(r.err, tc.message) {
				t.Fatalf("stderr:\n%s", r.err)
			}
			if tc.detail == proto.DetailKeychain && strings.Contains(r.err, "TPM") {
				t.Fatalf("a keychain has no TPM:\n%s", r.err)
			}
		})
	}
}

// status, policy and doctor never ask for the password.
func TestStatusSaysThePasswordModel(t *testing.T) {
	_, c := startHuman(t)
	c.tty = func() (*os.File, error) { t.Fatal("status opened the terminal"); return nil, nil }
	r := c.run("--lang", "en", "status")
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, i18n.EN.T().ApprovalHuman) {
		t.Fatalf("status:\n%s", r.out)
	}
}

// The password prompt names the CLI command and target so the person sees what
// they approve.
func TestApprovalPromptNamesVerbAndTarget(t *testing.T) {
	_, c := startHuman(t)
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	term, person := os.NewFile(uintptr(fds[0]), "tty"), os.NewFile(uintptr(fds[1]), "person")
	t.Cleanup(func() { term.Close(); person.Close() })
	if _, err := person.WriteString(humanPassword + "\n"); err != nil {
		t.Fatal(err)
	}
	c.tty = func() (*os.File, error) { return term, nil }
	c.run("--lang", "en", "notifications", "show", "0000000000001")
	_ = term.Close()
	buf := make([]byte, 512)
	n, _ := person.Read(buf)
	prompt := string(buf[:n])
	if !strings.Contains(prompt, "notifications show") || !strings.Contains(prompt, "0000000000001") {
		t.Fatalf("prompt %q, want command %q and target id", prompt, "notifications show")
	}
	if strings.Contains(prompt, proto.VerbShow) {
		t.Fatalf("prompt %q must show CLI command, not wire verb %q", prompt, proto.VerbShow)
	}
}

// Adapted from review 31 (N3): caller-chosen arguments in the password prompt
// have non-printable-ASCII bytes replaced with '?' and their length capped,
// and the prompt shows the CLI command rather than the wire verb.
func TestApprovalPromptSanitizesTarget(t *testing.T) {
	long := strings.Repeat("A", 120)
	cases := []struct {
		name    string
		args    []string
		wantCmd string
		wire    string
	}{
		{
			name:    "nif check control chars",
			args:    []string{"--lang", "en", "nif", "check", "X\r\x1b[2KPassword for list:", "name"},
			wantCmd: "nif check",
			wire:    proto.VerbNIFCheck,
		},
		{
			name:    "certificates download control chars",
			args:    []string{"--lang", "en", "certificates", "download", "X\r\x1b[2KPassword for list:"},
			wantCmd: "certificates download",
			wire:    proto.VerbCertificatesDownload,
		},
		{
			name:    "non-ASCII and long target",
			args:    []string{"--lang", "en", "certificates", "download", "ñ\u202e" + long},
			wantCmd: "certificates download",
			wire:    proto.VerbCertificatesDownload,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := startHuman(t)
			fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			term, person := os.NewFile(uintptr(fds[0]), "tty"), os.NewFile(uintptr(fds[1]), "person")
			t.Cleanup(func() { term.Close(); person.Close() })
			if _, err := person.WriteString(humanPassword + "\n"); err != nil {
				t.Fatal(err)
			}
			c.tty = func() (*os.File, error) { return term, nil }
			c.run(tc.args...)
			_ = term.Close()
			buf := make([]byte, 512)
			n, _ := person.Read(buf)
			// Strip the trailing newline written by readPassword after reading the password.
			prompt := strings.TrimSuffix(string(buf[:n]), "\n")
			if !strings.Contains(prompt, tc.wantCmd) {
				t.Fatalf("prompt %q does not contain command %q", prompt, tc.wantCmd)
			}
			if strings.Contains(prompt, tc.wire) {
				t.Fatalf("prompt %q contains wire verb %q", prompt, tc.wire)
			}
			for i := 0; i < len(prompt); i++ {
				if prompt[i] < 0x20 || prompt[i] > 0x7e {
					t.Fatalf("prompt %q contains non-printable-ASCII byte 0x%02x at %d", prompt, prompt[i], i)
				}
			}
			if strings.Contains(prompt, long) {
				t.Fatalf("prompt %q was not capped in length", prompt)
			}
		})
	}
}
