package setup

import (
	"context"
	"crypto"
	"crypto/rsa"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// groupRW is the read and write permission of the group of a file.
const groupRW = 0o060

// LocalTPM is the TPM of this machine: /dev/tpmrm0, or in a build with
// the aeattesthook tag the device SYSTEMD_TPM2_DEVICE names (swtpm). Its group is the
// group of the device file when that group may read and write it.
func LocalTPM(getenv func(string) string) *TPMDevice {
	dev, err := tpmkey.DeviceFromEnv(getenv)
	if err != nil {
		return nil
	}
	d := &TPMDevice{Open: dev.Opener()}
	info, err := os.Stat(dev.Path)
	if err != nil {
		return d
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode().Perm()&groupRW != groupRW || st.Gid == 0 {
		return d
	}
	if g, err := user.LookupGroupId(strconv.FormatUint(uint64(st.Gid), 10)); err == nil {
		d.Group = g.Name
	}
	return d
}

// keyPlace checks that the broker could use a key like pub inside the TPM:
// the broker can open the TPM, and the TPM imports such a key and signs
// with it.
func (s *session) keyPlace(pub crypto.PublicKey) error { return keyPlace(s.d.TPM, pub) }

// keyFitsTPM says whether t could hold a key like the one of ProbeKey.
func keyFitsTPM(t *TPMDevice) bool {
	probe, err := tpmkey.ProbeKey()
	return err == nil && keyPlace(t, probe) == nil
}

func keyPlace(t *TPMDevice, pub crypto.PublicKey) error {
	switch {
	case t == nil:
		return fmt.Errorf("%w: no TPM device", tpmkey.ErrUnsupported)
	case t.Group != TPMGroup:
		return fmt.Errorf("%w: the group %s cannot open the TPM", tpmkey.ErrUnsupported, TPMGroup)
	}
	return tpmkey.Supported(t.Open, pub)
}

// keyCheck is the check, before the certificate is read, that the key can
// live inside the TPM. Without it, the key is encrypted with the TPM, as
// before.
func (s *session) keyCheck(context.Context) error {
	if s.noTPM {
		return nil
	}
	if !s.tpmFits() {
		s.report(Event{Mark: MarkWarning, Text: s.t.KeyTPMFallback})
		return nil
	}
	s.keyTPM, s.probed = true, true
	return nil
}

// keyFits checks the key of the certificate when keyCheck did not check a
// key like it. A key that does not fit is encrypted with the TPM.
func (s *session) keyFits(pub crypto.PublicKey) {
	if !s.keyTPM {
		return
	}
	if k, ok := pub.(*rsa.PublicKey); ok && s.probed && k.N.BitLen() == tpmkey.ProbeBits {
		return
	}
	if err := s.keyPlace(pub); err != nil {
		s.keyTPM = false
		s.line(MarkWarning, s.t.KeyTPMFallback)
	}
}

// importKey puts the key of id into the TPM under auth, checks that the
// TPM signs with it, and writes the key file. A broker with a permanent
// authorization gets auth as an encrypted credential; one that asks a
// password at each use gets nothing that could give auth back.
func (s *session) importKey(ctx context.Context, c *changes, id *p12.Identity, auth []byte) error {
	conn, err := s.d.TPM.Open()
	if err != nil {
		return err
	}
	blob, err := tpmkey.Import(conn, id.Signer, auth)
	conn.Close()
	if err != nil {
		return err
	}
	signer, err := tpmkey.NewSigner(s.d.TPM.Open, blob, auth)
	if err == nil {
		err = signer.Check()
	}
	if err != nil {
		return err
	}
	file, err := tpmkey.EncodeFile(id.Chain, blob)
	if err != nil {
		return err
	}
	if err := c.mkdir(KeyDir, modeCredentialDir); err != nil {
		return err
	}
	if err := c.write(KeyPath, file, modeCredential); err != nil {
		return err
	}
	if s.human() {
		return nil
	}
	return c.encrypt(ctx, KeyAuthCredential, auth, false)
}

// storeKey keeps the key of id: inside the TPM when it can, or else
// encrypted with the TPM (or the host key, with --no-tpm) as a credential.
func (s *session) storeKey(ctx context.Context, c *changes, id *p12.Identity) error {
	if !s.keyTPM {
		pem, err := id.PEM()
		if err != nil {
			return err
		}
		defer clear(pem)
		if err := c.encrypt(ctx, CertCredential, pem, s.noTPM); err != nil {
			return err
		}
		if s.noTPM {
			s.line(MarkWarning, s.t.EncryptedNoTPM)
		} else {
			s.line(MarkOK, s.t.Encrypted)
		}
		return nil
	}
	auth, err := s.keyAuth()
	if err != nil {
		return err
	}
	defer clear(auth)
	if err := s.importKey(ctx, c, id, auth); err != nil {
		return err
	}
	s.line(MarkOK, s.t.KeyInTPM)
	return nil
}

// keySettings writes where the key is into st, and what seals a key kept
// as a credential.
func (s *session) keySettings(st *config.Settings) {
	st.KeyStorage, st.Approval, st.KeySealed = "", "", ""
	if s.mac() {
		st.KeyStorage, st.Approval = config.KeyStorageKeychain, config.ApprovalAgent
		if s.human() {
			st.Approval = config.ApprovalHuman
		}
		return
	}
	if s.keyTPM {
		st.KeyStorage, st.Approval = config.KeyStorageTPM, config.ApprovalAgent
		if s.human() {
			st.Approval = config.ApprovalHuman
		}
		return
	}
	st.KeySealed = config.SealedTPM
	if s.noTPM {
		st.KeySealed = config.SealedHost
	}
}

// units of this installation.
func (s *session) units() unitSet {
	u := unitsOf(s.settings())
	u.allUsers, u.network = s.allUsers, s.listen != ""
	return u
}

// replaceKey stores the key of id in place of the key of an installation
// with the settings old, and writes the configuration and the units when
// the place of the key changes. It returns the new settings.
func (s *session) replaceKey(ctx context.Context, c *changes, id *p12.Identity, old config.Settings) (config.Settings, error) {
	if err := s.storeKey(ctx, c, id); err != nil {
		return old, err
	}
	cur := old
	s.keySettings(&cur)
	if cur.KeyStorage == old.KeyStorage && cur.Approval == old.Approval && cur.KeySealed == old.KeySealed {
		return cur, nil
	}
	if err := s.editConfig(c, func(st *config.Settings) error {
		s.keySettings(st)
		return nil
	}); err != nil {
		return old, err
	}
	return cur, c.writeUnits(ctx, unitsOf(cur))
}

// removeLeftovers deletes the files of the old place of the key, once the
// broker works with the new one.
func (s *session) removeLeftovers(old, cur config.Settings) {
	authFile := filepath.Join(CredentialDir, KeyAuthCredential)
	var files []string
	switch {
	case old.KeyStorage == cur.KeyStorage:
		if cur.KeyStorage == config.KeyStorageTPM && cur.Approval == config.ApprovalHuman && old.Approval != cur.Approval {
			files = []string{authFile}
		}
	case old.KeyStorage == config.KeyStorageTPM:
		files = []string{KeyPath, authFile}
	default:
		files = []string{filepath.Join(CredentialDir, CertCredential)}
	}
	for _, f := range files {
		if err := removeFile(s.path(f)); err != nil {
			s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, err))
		}
	}
}

// moveKey is --tpm-key: it moves the key of an installation from its
// encrypted credential into the TPM. It decrypts the credential, imports
// the key, checks a signature, restarts the broker on the new unit and
// runs the self-test; only then it deletes the credential. A failure
// leaves the machine as it was.
func (s *session) moveKey(ctx context.Context, st config.Settings) error {
	if st.KeyStorage == config.KeyStorageTPM {
		s.line(MarkOK, s.t.KeyAlreadyInTPM)
		return nil
	}
	credential := filepath.Join(CredentialDir, CertCredential)
	pem, err := s.d.Run.Run(ctx, nil, cmdSystemdCreds, "decrypt", "--name="+CertCredential, s.path(credential), "-")
	defer clear(pem)
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.KeyNotMoved)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	id, err := p12.LoadPEM(pem, s.d.Now())
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.KeyNotMoved)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	if err := s.keyPlace(id.Signer.Public()); err != nil {
		s.line(MarkFailed, s.t.KeyTPMCannot, s.t.KeyNotMoved)
		return refuse("%v", err)
	}
	s.keyTPM = true

	c := &changes{root: s.d.Root, run: s.d.Run}
	restart := []string{"restart", ServiceUnit}
	// Registered first, so it runs last: the old files are back by then.
	c.onUndo(func(ctx context.Context) error {
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, restart...)
		return err
	})
	cur, err := s.replaceKey(ctx, c, id, st)
	if err == nil {
		err = c.systemctl(ctx, nil, restart...)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.keepOld(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if serr := s.selftest(ctx); serr != nil || ctx.Err() != nil {
		return s.keepOld(ctx, c, serr)
	}
	s.removeLeftovers(st, cur)
	s.line(MarkOK, s.t.KeyMoved)
	return nil
}

// keepOld undoes a move that failed.
func (s *session) keepOld(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if rerr := c.rollback(ctx); rerr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
	}
	s.line(MarkNone, s.t.KeyNotMoved)
	return err
}
