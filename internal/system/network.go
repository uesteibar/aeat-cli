package system

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Tailscale is the name and the addresses of this machine on its tailnet.
type Tailscale struct {
	Name      string // MagicDNS name, without the final dot
	Addresses []string
}

const tailscaleRunning = "Running"

// ParseTailscaleStatus reads tailscale status --json. A Tailscale that is
// not running is an error.
func ParseTailscaleStatus(data []byte) (Tailscale, error) {
	var st struct {
		BackendState string
		Self         struct {
			DNSName      string
			TailscaleIPs []string
		}
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return Tailscale{}, err
	}
	if st.BackendState != tailscaleRunning {
		return Tailscale{}, errors.New("tailscale is not running")
	}
	return Tailscale{Name: strings.TrimSuffix(st.Self.DNSName, "."), Addresses: st.Self.TailscaleIPs}, nil
}

// Tailscale reads the tailnet name and addresses of this machine.
func (h Host) Tailscale(ctx context.Context) (Tailscale, error) {
	out, err := h.Run.Run(ctx, nil, "tailscale", "status", "--json")
	if err != nil {
		return Tailscale{}, err
	}
	return ParseTailscaleStatus(out)
}

// ParseTailscaleSSH reads tailscale debug prefs: RunSSH is Tailscale SSH.
func ParseTailscaleSSH(data []byte) (bool, error) {
	var prefs struct{ RunSSH bool }
	if err := json.Unmarshal(data, &prefs); err != nil {
		return false, err
	}
	return prefs.RunSSH, nil
}

// TailscaleSSH reports whether Tailscale SSH is on. A machine without
// Tailscale gives false and no error.
func (h Host) TailscaleSSH(ctx context.Context) (bool, error) {
	out, err := h.Run.Run(ctx, nil, "tailscale", "debug", "prefs")
	if NotInstalled(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return ParseTailscaleSSH(out)
}

// LocalAddresses lists the addresses of this machine that another machine
// can reach: no loopback and no link-local addresses, IPv4 first.
func LocalAddresses() ([]string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	return localAddresses(addrs), nil
}

func localAddresses(addrs []net.Addr) []string {
	var v4, v6 []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() || n.IP.IsUnspecified() {
			continue
		}
		if n.IP.To4() != nil {
			v4 = append(v4, n.IP.String())
		} else {
			v6 = append(v6, n.IP.String())
		}
	}
	return append(v4, v6...)
}

// SSH units that systemd may run. Ubuntu listens with ssh.socket and starts
// the service at the first connection.
var sshUnits = []string{"sshd.service", "ssh.service", "sshd.socket", "ssh.socket"}

const unitActive = "active"

// SSHRunning reports whether an SSH server unit is active. It returns an
// error only when systemctl exists outside the trusted directories so
// doctor can report the check as skipped rather than OK.
func (h Host) SSHRunning(ctx context.Context) (bool, error) {
	for _, unit := range sshUnits {
		out, err := h.Run.Run(ctx, nil, "systemctl", "is-active", unit)
		if errors.Is(err, ErrUntrustedTool) {
			return false, err
		}
		if strings.TrimSpace(string(out)) == unitActive {
			return true, nil
		}
	}
	return false, nil
}

// CountKeys counts the keys of an authorized_keys file.
func CountKeys(r io.Reader) int {
	n := 0
	_ = eachLine(r, func(string) { n++ })
	return n
}

// AuthorizedKeys counts the SSH keys that may log in as the user with the
// home directory home. A missing file has none. Root reads a file that the
// user controls: a link or a FIFO in its place counts nothing.
func AuthorizedKeys(home string) int {
	f, err := os.OpenFile(filepath.Join(home, ".ssh", "authorized_keys"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return CountKeys(f)
}
