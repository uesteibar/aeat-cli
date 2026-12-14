package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

const (
	tpmKeyFlag   = "--tpm-key"
	approvalFlag = "--approval"
	rememberFlag = "--remember"
	rememberFor  = "15m"
	// usePassword is the password of each use: not the one of the .p12.
	usePassword = "caballo-bateria-grapa-42"
	wrongUse    = "otra-cosa-de-doce-o-mas"
	swtpmSocket = "/run/swtpm/sock"
	tpmGroup    = setup.TPMGroup
	// profileFile is a swtpm profile without the RSA signature schemes:
	// such a TPM imports an RSA key but refuses to sign with it.
	profileFile   = "/etc/aeat-sys-swtpm-profile.json"
	profileDropIn = "/etc/systemd/system/swtpm.service.d/profile.conf"
	// noRSASigning is the default-v1 profile of swtpm 0.10 without rsassa
	// and rsapss.
	noRSASigning = `{"Name":"custom","Algorithms":"rsa,rsa-min-size=1024,tdes,tdes-min-size=128,sha1,hmac,aes,aes-min-size=128,mgf1,keyedhash,xor,sha256,sha384,sha512,null,rsaes,oaep,ecdsa,ecdh,ecdaa,sm2,ecschnorr,ecmqv,kdf1-sp800-56a,kdf2,kdf1-sp800-108,ecc,ecc-min-size=192,ecc-nist,ecc-bn,ecc-sm2-p256,symcipher,camellia,camellia-min-size=128,cmac,ctr,ofb,cbc,cfb,ecb"}`
	jsonStart    = `{"v":`
)

// listsAs checks that user lists the notifications through the broker.
func (s *sc) listsAs(m *box, user, what string) {
	var list proto.ListResult
	if s.decode(m.aeat(user, "notifications", "list", jsonFlag), &list) {
		s.check(slices.ContainsFunc(list.Items, func(it proto.Item) bool { return it.ID == itemCommunication }),
			"%s, %d items", what, len(list.Items))
	}
}

// noOldCredential checks that the PEM credential of the certificate is
// gone: systemd-creds finds nothing to decrypt under its name.
func (s *sc) noOldCredential(m *box) {
	old := filepath.Join(setup.CredentialDir, setup.CertCredential)
	s.check(!m.exists(old), "%s does not exist", old)
	res := m.sh("systemd-creds decrypt --name=" + setup.CertCredential + " " + old + " - >/dev/null")
	s.check(res.code != 0, "systemd-creds decrypt of %s finds nothing", setup.CertCredential)
	res = m.sh("grep -rl 'PRIVATE KEY' " + setup.CredentialDir + " " + setup.KeyDir + " " + setup.ConfigDir + " || true")
	s.check(strings.TrimSpace(res.stdout) == "", "no file of aeat holds a PEM private key")
}

// keyInTPM checks a broker whose key lives in the TPM.
func (s *sc) keyInTPM(m *box) {
	s.check(m.exists(setup.KeyPath), "%s exists", setup.KeyPath)
	mode := strings.TrimSpace(m.sh("stat -c '%a %U' " + setup.KeyPath).stdout)
	s.check(mode == "600 root", "%s is 600 root (%s)", setup.KeyPath, mode)
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckKey) == setup.StateOK && checkText(r, setup.CheckKey) == i18n.EN.Sec().KeyInTPM,
		"doctor: %s", i18n.EN.Sec().KeyInTPM)
}

// tpmKey: a fresh setup imports the key into the TPM. No PEM credential
// is left, and the broker signs the mTLS handshake with the TPM, also
// after a reboot.
func tpmKey(s *sc) {
	m, _ := s.installedHere("--caller", userAgent, "--comparecer", comparecerOff)
	s.keyInTPM(m)
	s.noOldCredential(m)
	auth := filepath.Join(setup.CredentialDir, setup.KeyAuthCredential)
	s.check(m.exists(auth), "the TPM auth value of the key is the encrypted credential %s", auth)
	s.listsAs(m, userAgent, "agent lists with mTLS through the TPM signer")
	var st proto.StatusResult
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &st) {
		s.check(st.Approval == proto.ApprovalAgent, "status: approval %q", st.Approval)
	}

	// A docker restart would lose the fake AEAT; the TPM restarts with
	// startup-clear, as at power on, and the broker loads the key again.
	s.note("the TPM and the broker restart: the TPM still signs with the key")
	s.ok(m.sh("systemctl restart "+swtpmUnit+" && systemctl restart "+brokerUnit), "restart swtpm and the broker")
	s.listsAs(m, userAgent, "agent lists after the restart")
}

// tpmMigrate: a machine set up the old way, with the certificate as a PEM
// credential encrypted with the TPM, moves the key inside with --tpm-key
// and keeps working.
func tpmMigrate(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	s.note("the group %s cannot open the TPM: setup takes the old path, as an older version did", tpmGroup)
	m.sh("chgrp root " + swtpmSocket)
	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	if !s.ok(res, "setup the old way") {
		m.journal()
		s.fatal("setup failed")
	}
	old := filepath.Join(setup.CredentialDir, setup.CertCredential)
	s.check(m.exists(old) && !m.exists(setup.KeyPath), "the key is the credential %s", old)
	s.listsAs(m, userAgent, "agent lists with the old credential")

	s.note("the TPM can open again: doctor names the move, --tpm-key does it")
	m.sh("chgrp " + tpmGroup + " " + swtpmSocket)
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckKey) == setup.StateWarning, "doctor: the key could move into the TPM")
	before := m.brokerPID()
	if !s.ok(m.aeat(userRoot, "setup", tpmKeyFlag), "sudo aeat setup --tpm-key") {
		m.journal()
		s.fatal("the move failed")
	}
	now := m.brokerPID()
	s.check(now != "" && now != before, "the broker restarted (PID %s, before %s)", now, before)
	s.keyInTPM(m)
	s.noOldCredential(m)
	s.listsAs(m, userAgent, "agent lists with the key in the TPM")
}

// approvalHuman: each use asks for a password in the terminal of the
// caller. Without a terminal the broker refuses; a wrong password counts
// against the lockout of the TPM; --remember keeps the right one until
// aeat lock.
func approvalHuman(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	res := m.setup([]string{usePassword, usePassword, password},
		setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff, approvalFlag, config.ApprovalHuman)...)
	if !s.ok(res, "setup --approval human") {
		m.journal()
		s.fatal("setup failed")
	}
	t := i18n.EN.S()
	s.check(strings.Contains(res.stdout, t.ApprovalNotP12), "setup says the password is not the one of the .p12")
	s.check(strings.Contains(res.stdout, fmt.Sprintf(t.ApprovalChosen, t.ApprovalEachUse)), "setup: %s", t.ApprovalEachUse)
	auth := filepath.Join(setup.CredentialDir, setup.KeyAuthCredential)
	s.check(!m.exists(auth), "no credential holds the TPM auth value (%s)", auth)
	s.keyInTPM(m)

	s.note("status needs no password; a verb without a terminal is refused")
	var st proto.StatusResult
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &st) {
		s.check(st.Approval == proto.ApprovalHuman, "status: approval %q", st.Approval)
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "list without a terminal")

	s.note("a wrong password, typed in a terminal")
	s.refused(m.typing(userAgent, wrongUse, "notifications", "list", jsonFlag), proto.CodeApprovalWrong, "list with a wrong password")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckApproval) == setup.StateWarning, "doctor: no timer can check")
	s.check(checkState(r, setup.CheckLockout) == setup.StateOK, "doctor: the TPM is not locked: %s", checkText(r, setup.CheckLockout))

	s.note("the right password")
	var list proto.ListResult
	if s.decode(m.typing(userAgent, usePassword, "notifications", "list", jsonFlag), &list) {
		s.check(len(list.Items) > 0, "agent lists with the right password, %d items", len(list.Items))
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "the next use asks again")

	s.note("--remember keeps it; aeat lock forgets it")
	s.ok(m.typing(userAgent, usePassword, "notifications", "list", rememberFlag, rememberFor, jsonFlag), "list --remember "+rememberFor)
	s.listsAs(m, userAgent, "the next use, without a terminal, needs no password")
	var lock proto.LockResult
	if s.decode(m.aeat(userAgent, "lock", jsonFlag), &lock) {
		s.check(lock.Forgotten, "aeat lock forgot the password")
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "after aeat lock the use asks again")
}

// tpmFallback: a TPM that imports an RSA key but cannot sign with it.
// setup and doctor say so in one line and take the path of before; a
// password at each use needs the key inside, so it fails in one line.
func tpmFallback(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	s.note("a fresh TPM without the RSA signature schemes")
	m.sh("systemctl stop " + swtpmUnit + " && rm -rf " + swtpmState + "/* && printf '%s' '" + noRSASigning + "' > " + profileFile +
		" && mkdir -p " + filepath.Dir(profileDropIn) +
		" && printf '[Service]\\nExecStart=\\nExecStart=/usr/bin/swtpm socket --tpm2 --tpmstate dir=" + swtpmState +
		" --server type=unixio,path=" + swtpmSocket + " --ctrl type=unixio,path=" + swtpmSocket + ".ctrl --flags startup-clear --profile file=" + profileFile + "\\n' > " + profileDropIn +
		" && systemctl daemon-reload && systemctl start " + swtpmUnit)

	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff, approvalFlag, config.ApprovalHuman)...)
	s.failed(res, "setup --approval human")
	s.check(strings.Contains(res.stdout, i18n.EN.S().ApprovalNeedsTPM), "setup: %s", i18n.EN.S().ApprovalNeedsTPM)
	s.nothingInstalled(m)

	res = m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	if !s.ok(res, "setup") {
		m.journal()
		s.fatal("setup failed")
	}
	s.check(strings.Contains(res.stdout, i18n.EN.S().KeyTPMFallback), "setup: %s", i18n.EN.S().KeyTPMFallback)
	old := filepath.Join(setup.CredentialDir, setup.CertCredential)
	s.check(m.exists(old) && !m.exists(setup.KeyPath), "the key is the credential %s", old)
	s.listsAs(m, userAgent, "agent lists with the credential")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckKey) == setup.StateOK && checkText(r, setup.CheckKey) == i18n.EN.Sec().KeyExportable,
		"doctor: %s", i18n.EN.Sec().KeyExportable)
}

// typing runs the installed aeat as user in a pseudo terminal and types
// pw at the password prompt. The response is the JSON line after it.
func (b *box) typing(user, pw string, args ...string) result {
	line := quote(append([]string{b.aeatBin(), langFlag, lang}, args...))
	ctx, cancel := context.WithTimeout(b.s.ctx, commandTimeout)
	defer cancel()
	cmd := b.command(ctx, user, true, nil, b.pty(line)...)
	stdin, err := cmd.StdinPipe()
	b.s.must(err, "stdin of script")
	var out syncBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	b.s.must(cmd.Start(), "start script")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	prompt, _, _ := strings.Cut(i18n.EN.T().ApprovalPrompt, "%s")
	typed, runErr, finished := false, error(nil), false
	for !finished {
		select {
		case runErr = <-done:
			finished = true
		case <-time.After(waitStep):
			if !typed && strings.Contains(out.String(), prompt) {
				time.Sleep(echoSettle)
				_, _ = io.WriteString(stdin, pw+"\n")
				typed = true
			}
			if b.ptyDone(out.String()) {
				_ = stdin.Close()
			}
		}
	}
	text, code := b.ptyExit(strings.ReplaceAll(out.String(), "\r\n", "\n"), runErr)
	res := result{stdout: text, code: code}
	b.s.printf("%s@%s$ %s   (in a pseudo terminal; the harness types the password)\n%s[exit %d, %.1fs]\n",
		user, b.label, line, text, res.code, time.Since(start).Seconds())
	b.s.check(typed, "aeat asked for the password in the terminal")
	b.s.check(!strings.Contains(text, pw), "the password typed at the prompt does not show on the terminal")
	if i := strings.Index(text, jsonStart); i >= 0 && slices.Contains(args, jsonFlag) {
		res.resp = b.s.parse(text[i:])
	}
	return res
}
