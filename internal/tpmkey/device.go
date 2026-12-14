package tpmkey

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/google/go-tpm/tpm2/transport"
)

// EnvDevice names the TPM for systemd-creds, and for this package too, so
// that both always use the same chip. Only builds with the aeattesthook
// tag read it: a release build always opens DefaultDevice.
const EnvDevice = "SYSTEMD_TPM2_DEVICE"

// DefaultDevice is the TPM of the machine, through the resource manager of
// the kernel: it flushes what a process leaves loaded.
const DefaultDevice = "/dev/tpmrm0"

const (
	headerSize  = 10      // tag, size and code of a TPM response
	maxResponse = 1 << 16 // far above any response of the commands used here
	ioTimeout   = 2 * time.Minute
)

// Opener opens a connection to the TPM. The caller closes it.
type Opener func() (transport.TPMCloser, error)

// Device is where the TPM is: a character device, or the Unix socket of
// swtpm, the software TPM of the tests.
type Device struct {
	Path   string
	Socket bool
}

// Opener opens d.
func (d Device) Opener() Opener {
	return func() (transport.TPMCloser, error) {
		if d.Socket {
			c, err := net.DialTimeout("unix", d.Path, ioTimeout)
			if err != nil {
				return nil, fmt.Errorf("tpm: %w", err)
			}
			t := &stream{conn: c}
			// swtpm has no resource manager: drop what a process that
			// died left loaded. swtpm serves one connection at a time,
			// so nothing else is using those objects now.
			flushTransient(t)
			return t, nil
		}
		info, err := os.Lstat(d.Path)
		if err != nil {
			return nil, fmt.Errorf("tpm: %w", err)
		}
		if info.Mode().Type() != fs.ModeDevice|fs.ModeCharDevice {
			return nil, fmt.Errorf("tpm: %s is not a character device", d.Path)
		}
		f, err := os.OpenFile(d.Path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, fmt.Errorf("tpm: %w", err)
		}
		return transport.FromReadWriteCloser(f), nil
	}
}

// stream is a TPM on a byte stream: a response may come in pieces.
type stream struct {
	conn net.Conn
}

func (s *stream) Send(cmd []byte) ([]byte, error) {
	s.conn.SetDeadline(time.Now().Add(ioTimeout))
	if _, err := s.conn.Write(cmd); err != nil {
		return nil, fmt.Errorf("tpm: send: %w", err)
	}
	head := make([]byte, headerSize)
	if _, err := io.ReadFull(s.conn, head); err != nil {
		return nil, fmt.Errorf("tpm: read: %w", err)
	}
	size := binary.BigEndian.Uint32(head[2:6])
	if size < headerSize || size > maxResponse {
		return nil, errors.New("tpm: a response of a wrong size")
	}
	rsp := make([]byte, size)
	copy(rsp, head)
	if _, err := io.ReadFull(s.conn, rsp[headerSize:]); err != nil {
		return nil, fmt.Errorf("tpm: read: %w", err)
	}
	return rsp, nil
}

func (s *stream) Close() error { return s.conn.Close() }
