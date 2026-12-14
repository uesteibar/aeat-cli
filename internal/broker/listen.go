package broker

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
)

// Socket activation (sd_listen_fds): systemd passes the sockets from file
// descriptor 3 on, with their names in LISTEN_FDNAMES.
const (
	listenFDsStart   = 3
	envListenPID     = "LISTEN_PID"
	envListenFDs     = "LISTEN_FDS"
	envListenFDNames = "LISTEN_FDNAMES"
)

// FileDescriptorName= of the socket units that setup installs.
const (
	FDNameBroker = "broker" // the caller socket; also a single unnamed socket
	FDNameAdmin  = "admin"
)

// Modes of the sockets the broker binds itself.
const (
	modeOwnerOnly os.FileMode = 0o600
	modeAnyUser   os.FileMode = 0o666 // the caller list decides, by peer credentials
)

// activated returns the sockets that systemd passed to this process, by
// name. It returns none when the variables are for another process.
func activated(getenv func(string) string, start int) (map[string]net.Listener, error) {
	pid, err := strconv.Atoi(getenv(envListenPID))
	if err != nil || pid != os.Getpid() {
		return nil, nil
	}
	n, err := strconv.Atoi(getenv(envListenFDs))
	if err != nil || n < 1 {
		return nil, fmt.Errorf("broker: socket activation: %s=%q", envListenFDs, getenv(envListenFDs))
	}
	var names []string
	if s := getenv(envListenFDNames); s != "" {
		names = strings.Split(s, ":")
	} else if n == 1 {
		names = []string{FDNameBroker}
	}
	if len(names) != n {
		return nil, fmt.Errorf("broker: socket activation: %d sockets, names %q", n, names)
	}
	out := map[string]net.Listener{}
	fail := func(err error) (map[string]net.Listener, error) {
		for _, l := range out {
			l.Close()
		}
		return nil, fmt.Errorf("broker: socket activation: %w", err)
	}
	for _, name := range names {
		if (name != FDNameBroker && name != FDNameAdmin) || out[name] != nil {
			return fail(fmt.Errorf("unexpected socket %q", name))
		}
	}
	for i, name := range names {
		f := os.NewFile(uintptr(start+i), name)
		l, err := net.FileListener(f)
		f.Close()
		if err != nil {
			return fail(fmt.Errorf("%s: %w", name, err))
		}
		if _, ok := l.(*net.UnixListener); !ok {
			l.Close()
			return fail(fmt.Errorf("%s is not a Unix socket", name))
		}
		out[name] = l
	}
	return out, nil
}

// socketMode opens the caller socket to other users only when the caller
// list names one.
func socketMode(cfg *config.Config, self uint32) os.FileMode {
	if cfg.Callers.LocalAll {
		return modeAnyUser
	}
	for _, c := range cfg.Callers.Local {
		if c.UID != self {
			return modeAnyUser
		}
	}
	return modeOwnerOnly
}

// bindUnix listens on path. It replaces a stale socket file, but never a
// socket that another process still answers on, nor any other file.
func bindUnix(path string, mode os.FileMode) (*net.UnixListener, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("broker: %s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("broker: %s: another process listens on it", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("broker: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("broker: %w", err)
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		l.Close()
		return nil, fmt.Errorf("broker: %w", err)
	}
	return l, nil
}

// tlsConfig of the network listener: TLS 1.3 only, and a self-signed
// client certificate is required. Its chain and dates are not checked: the
// broker matches its fingerprint against the caller list.
func (b *Broker) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{*b.server},
		ClientAuth:            tls.RequireAnyClientCert,
		VerifyPeerCertificate: verifySelfSigned,
	}
}
