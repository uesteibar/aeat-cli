package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// TraceReadme is the file aeat trace export adds to the copied trace.
const TraceReadme = "README.txt"

// traceExportPrefix names the default export folder, with the UTC time.
const traceExportPrefix = "aeat-trace-"

// maxTraceFile is the most the export reads of one trace file: one request
// and a response of at most aeat.MaxResponseBytes.
const maxTraceFile = 2 * aeat.MaxResponseBytes

// unknownInfo stands for a field of the README the broker did not record.
const unknownInfo = "-"

// TraceExport is what aeat trace export copies, and where.
type TraceExport struct {
	Since time.Time // zero: every file
	Out   string    // empty: a new folder in the current directory
}

// TraceExported is the result of aeat trace export.
type TraceExported struct {
	Folder string `json:"folder"`
	Files  int    `json:"files"`
	// Skipped counts the entries with the name of a trace file that are
	// not regular files. The export leaves them out.
	Skipped int `json:"skipped,omitempty"`
}

// ExportTrace is aeat trace export: it copies the trace files of the
// broker, from Since on, to a new folder with a README.
func ExportTrace(_ context.Context, d Deps, o Options, e TraceExport) (TraceExported, error) {
	s := newSession(d, o)
	dir, err := openTraceDir(s.path(s.brokerStateDir()))
	if errors.Is(err, fs.ErrNotExist) {
		s.line(MarkFailed, s.t.TraceNone)
		return TraceExported{}, fail(proto.CodeNotFound, "no trace in %s", s.brokerTraceDir())
	}
	if err != nil {
		return TraceExported{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return TraceExported{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	out, dst, err := s.exportFolder(e.Out)
	if err != nil {
		return TraceExported{}, err
	}
	defer dst.Close()
	n, skipped := 0, 0
	for _, en := range entries {
		at, ok := traceTime(en.Name())
		if !ok || (!e.Since.IsZero() && at.Before(e.Since)) {
			continue
		}
		data, err := readTraceEntry(dir, en)
		if errors.Is(err, errNotRegular) {
			skipped++
			continue
		}
		if err == nil {
			err = writePrivate(dst, en.Name(), data)
		}
		if err != nil {
			return TraceExported{}, &Error{Code: proto.CodeInternal, Err: err}
		}
		n++
	}
	if err := s.writeReadme(dir, dst, e.Since, n); err != nil {
		return TraceExported{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	if skipped > 0 {
		s.line(MarkWarning, fmt.Sprintf(s.t.TraceSkipped, skipped))
	}
	s.line(MarkOK, fmt.Sprintf(s.t.TraceExported, n))
	return TraceExported{Folder: out, Files: n, Skipped: skipped}, nil
}

// openTraceDir opens the trace folder inside the state folder of the
// broker. The broker user owns both, and root reads them here: a trace
// folder that is a link to a place outside the state folder is refused,
// and nothing opened through the result leaves the trace folder.
func openTraceDir(state string) (*os.Root, error) {
	st, err := os.OpenRoot(state)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return st.OpenRoot(broker.TraceDirName)
}

// readTraceEntry reads the entry en of dir. It gives errNotRegular for a
// link, a pipe or anything else that is not a regular file, at the
// listing or at the open: the entry may change between the two.
func readTraceEntry(dir *os.Root, en fs.DirEntry) ([]byte, error) {
	if !en.Type().IsRegular() {
		return nil, errNotRegular
	}
	f, err := dir.OpenFile(en.Name(), os.O_RDONLY|noFollow, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errNotRegular
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	// The broker user can grow the file after the Stat.
	data, err := io.ReadAll(io.LimitReader(f, maxTraceFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTraceFile {
		return nil, fmt.Errorf("%s: %w", en.Name(), errTooLarge)
	}
	return data, nil
}

// exportFolder makes the new folder of the export, only for root, and
// opens it. Everything after the Mkdir goes through the opened parent:
// a link put at the path in the meantime leads nowhere else. The umask can
// only take bits away from 0700.
func (s *session) exportFolder(out string) (string, *os.Root, error) {
	if out == "" {
		out = traceExportPrefix + s.d.Now().UTC().Format("20060102T150405Z")
	}
	out, err := filepath.Abs(out)
	if err != nil {
		return "", nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	parent, err := os.OpenRoot(filepath.Dir(out))
	if err != nil {
		return "", nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	defer parent.Close()
	name := filepath.Base(out)
	if err := parent.Mkdir(name, 0o700); errors.Is(err, fs.ErrExist) {
		s.line(MarkFailed, fmt.Sprintf(s.t.TraceOutExists, out))
		return "", nil, refuse("%s exists", out)
	} else if err != nil {
		return "", nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	dst, err := parent.OpenRoot(name)
	if err != nil {
		return "", nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	info, err := dst.Stat(".")
	if err == nil && (info.Mode().Perm()&0o077 != 0 || faultOf(info, Owner{UID: uint32(os.Geteuid())}) != faultNone) {
		err = fmt.Errorf("%s: not the folder this export made", out)
	}
	if err != nil {
		dst.Close()
		return "", nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	return out, dst, nil
}

// traceTime reads the UTC time at the start of a trace file name.
func traceTime(name string) (time.Time, bool) {
	layout := broker.TraceTimeLayout + "Z"
	if !strings.HasSuffix(name, ".txt") || len(name) < len(layout) {
		return time.Time{}, false
	}
	at, err := time.Parse(layout, name[:len(layout)])
	return at, err == nil
}

func (s *session) writeReadme(dir, dst *os.Root, since time.Time, n int) error {
	info := broker.TraceInfo{Holder: unknownInfo, Version: unknownInfo, Environment: unknownInfo}
	data, err := readInfo(dir)
	if err != nil {
		return err
	}
	if data != nil {
		if err := json.Unmarshal(data, &info); err != nil {
			return err
		}
	}
	from := s.t.TraceSinceAll
	if !since.IsZero() {
		from = since.UTC().Format(time.RFC3339)
	}
	text := fmt.Sprintf(s.t.TraceReadme, info.Holder, info.Version, info.Environment, from, n,
		s.d.Now().UTC().Format(time.RFC3339))
	return writePrivate(dst, TraceReadme, []byte(text))
}

// readInfo reads what the broker recorded for the README; nil when the
// file is missing or is not a regular file.
func readInfo(dir *os.Root) ([]byte, error) {
	en, err := dir.Lstat(broker.TraceInfoFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := readTraceEntry(dir, fs.FileInfoToDirEntry(en))
	if errors.Is(err, errNotRegular) {
		return nil, nil
	}
	return data, err
}

// writePrivate writes a new file in dir that only its owner reads.
func writePrivate(dir *os.Root, name string, data []byte) error {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
