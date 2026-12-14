package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// unitsOf is the set of units of an installation with these settings.
func unitsOf(st config.Settings) unitSet {
	tpmKey := st.KeyStorage == config.KeyStorageTPM
	return unitSet{
		allUsers: st.LocalAll,
		network:  st.Network != "",
		tpmKey:   tpmKey,
		keyAuth:  tpmKey && st.Approval != config.ApprovalHuman,
	}
}

// outdatedUnits names the installed unit files that are not the ones this
// version writes for the settings: another content, or no file. An older
// version leaves such files behind: setup wrote them once, and a new
// binary alone does not change them.
func outdatedUnits(root string, st config.Settings) ([]string, error) {
	var out []string
	for _, u := range unitsOf(st).files() {
		data, err := os.ReadFile(filepath.Join(root, UnitDir, u.name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err != nil || string(data) != u.content {
			out = append(out, u.name)
		}
	}
	return out, nil
}

// unitsLine warns in the state of flow C about units of an older version.
func (s *session) unitsLine(st config.Settings) {
	if names, err := outdatedUnits(s.d.Root, st); err == nil && len(names) > 0 {
		s.line(MarkWarning, s.t.UnitsOutdated)
	}
}

// update brings an installation to this version: the binary as a file of
// root, the unit files of this version, and a restart of the sockets and
// the broker. It needs no certificate file and makes no call to the AEAT.
// A broker that does not answer afterwards gets the old files back.
func (s *session) update(ctx context.Context, st config.Settings) error {
	if s.mac() {
		return s.macUpdate(ctx, st)
	}
	certificates, err := s.unsavedCertificates(ctx, st)
	if err != nil {
		return s.stopped(ctx, err)
	}
	if err := s.binaryDir(s.t.NothingChanged); err != nil {
		return err
	}
	c := &changes{root: s.d.Root, run: s.d.Run}
	restart := append([]string{"restart"}, unitNames...)
	// Registered first, so it runs last: the old files are back by then.
	c.onUndo(func(ctx context.Context) error {
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, restart...)
		return err
	})
	if certificates != "" {
		err = s.editConfig(c, func(st *config.Settings) error {
			st.CertificatesRequest = certificates
			return nil
		})
	}
	if err == nil {
		err = c.copyBinary(s.d.Binary, s.d.Owner)
	}
	if err == nil {
		err = c.writeUnits(ctx, unitsOf(st))
	}
	if err == nil {
		err = c.systemctl(ctx, nil, restart...)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.undoUpdate(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if _, perr := s.d.Broker.Status(ctx); perr != nil || ctx.Err() != nil {
		var failed *Error
		if perr != nil {
			why, ok := BrokerLine(s.o.Lang, perr)
			if !ok {
				why = fmt.Sprintf(s.t.BrokerFailed, brokerDetail(perr))
			}
			s.line(MarkFailed, why)
			failed = &Error{Code: perr.Code, Err: perr}
		}
		return s.undoUpdate(ctx, c, failed)
	}
	s.show(Event{Kind: KindLine, Mark: MarkOK, Text: s.t.Updated,
		Lines: []string{fmt.Sprintf(s.t.UpdatedFiles, s.path(BinaryPath), strings.Join(unitNames, listSeparator))}})
	return nil
}

// unsavedCertificates is the certificates switch that an update saves: an
// installation from before the switch has no value. The flag counts, else
// the question when there is a terminal. Empty: save nothing, the switch
// stays off. A saved value is kept as it is: config set changes it.
func (s *session) unsavedCertificates(ctx context.Context, st config.Settings) (string, error) {
	if st.CertificatesRequest != "" {
		return "", nil
	}
	if s.o.Certificates == "" && !s.o.Interactive {
		s.line(MarkNone, s.t.CertificatesUnsaved)
		return "", nil
	}
	if err := s.certificates(ctx); err != nil {
		return "", err
	}
	return s.o.Certificates, nil
}

func (s *session) undoUpdate(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if rerr := c.rollback(ctx); rerr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
	}
	s.line(MarkNone, s.t.NothingChanged)
	return err
}
