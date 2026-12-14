package system

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	tpmEncrypt = "systemd-creds encrypt --with-key=tpm2 --name=" + tpmCheckName + " - -"
	tpmDecrypt = "systemd-creds decrypt --name=" + tpmCheckName + " - -"
)

func TestTPMRoundTrip(t *testing.T) {
	ctx := context.Background()
	ok := &fakeRunner{answers: map[string]fakeAnswer{tpmEncrypt: {echo: true}, tpmDecrypt: {echo: true}}}
	if err := (Host{Run: ok}).TPM(ctx); err != nil {
		t.Errorf("a working round trip: %v", err)
	}

	down := &fakeRunner{answers: map[string]fakeAnswer{tpmEncrypt: {err: errors.New("exit status 1")}}}
	if err := (Host{Run: down}).TPM(ctx); err == nil {
		t.Error("encryption fails: want an error")
	}

	// A decryption that gives back other bytes is not a TPM that works.
	wrong := &fakeRunner{answers: map[string]fakeAnswer{tpmEncrypt: {echo: true}, tpmDecrypt: {out: []byte("other")}}}
	if err := (Host{Run: wrong}).TPM(ctx); err == nil {
		t.Error("a round trip that changes the value: want an error")
	}
}

func TestParseSystemdVersion(t *testing.T) {
	v, err := ParseSystemdVersion("systemd 257 (257.5-1-arch)\n+PAM +AUDIT -SELINUX\n")
	if err != nil || v != 257 {
		t.Errorf("version = %d, %v; want 257", v, err)
	}
	if _, err := ParseSystemdVersion("something else\n"); err == nil {
		t.Error("not systemd: want an error")
	}
}

// fakeSys builds /sys/dev/block entries: dev is MAJ:MIN, uuid the content
// of dm/uuid ("" for a plain disk), slaves the devices below it.
type fakeSys struct{ root string }

func (s fakeSys) device(t *testing.T, path, uuid string) string {
	t.Helper()
	dir := filepath.Join(s.root, path)
	if err := os.MkdirAll(filepath.Join(dir, "slaves"), 0o755); err != nil {
		t.Fatal(err)
	}
	if uuid != "" {
		if err := os.MkdirAll(filepath.Join(dir, "dm"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "dm", "uuid"), []byte(uuid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRootEncryption(t *testing.T) {
	sys := fakeSys{root: t.TempDir()}
	sys.device(t, "dev/block/254:0", "CRYPT-LUKS2-0123-root")
	sys.device(t, "dev/block/8:2", "")
	sys.device(t, "dev/block/254:3", "LVM-abc")
	sys.device(t, "dev/block/254:3/slaves/dm-2", "CRYPT-LUKS2-4567-lvm")
	sys.device(t, "dev/block/254:4", "LVM-plain")

	noStat := func(string) (string, error) { return "", errors.New("no stat") }
	cases := []struct {
		name      string
		mountinfo string
		stat      func(string) (string, error)
		want      Encryption
	}{
		{"luks", "22 1 254:0 / / rw,relatime shared:1 - ext4 /dev/mapper/root rw\n", noStat,
			Encryption{Known: true, Encrypted: true, FSType: "ext4", Source: "/dev/mapper/root"}},
		{"plain partition", "22 1 8:2 / / rw shared:1 - ext4 /dev/sda2 rw\n", noStat,
			Encryption{Known: true, FSType: "ext4", Source: "/dev/sda2"}},
		{"lvm on luks", "22 1 254:3 / / rw shared:1 - xfs /dev/mapper/vg-root rw\n", noStat,
			Encryption{Known: true, Encrypted: true, FSType: "xfs", Source: "/dev/mapper/vg-root"}},
		{"lvm without luks", "22 1 254:4 / / rw shared:1 - xfs /dev/mapper/vg-plain rw\n", noStat,
			Encryption{Known: true, FSType: "xfs", Source: "/dev/mapper/vg-plain"}},
		// btrfs shows an anonymous device number: the source names the device.
		{"btrfs", "30 1 0:27 /@ / rw shared:1 - btrfs /dev/mapper/root rw,subvol=/@\n",
			func(p string) (string, error) {
				if p == "/dev/mapper/root" {
					return "254:0", nil
				}
				return "", errors.New("unknown")
			},
			Encryption{Known: true, Encrypted: true, FSType: "btrfs", Source: "/dev/mapper/root"}},
		{"overlay in a container", "500 400 0:52 / / rw - overlay overlay rw,lowerdir=/x\n", noStat,
			Encryption{FSType: "overlay", Source: "overlay"}},
		{"the last mount of / wins", "1 0 8:2 / / rw - ext4 /dev/sda2 rw\n2 1 254:0 / / rw - ext4 /dev/mapper/root rw\n", noStat,
			Encryption{Known: true, Encrypted: true, FSType: "ext4", Source: "/dev/mapper/root"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RootEncryption(strings.NewReader(c.mountinfo), sys.root, c.stat)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
	if _, err := RootEncryption(strings.NewReader("1 0 8:2 /home /home rw - ext4 /dev/sda3 rw\n"), sys.root, noStat); err == nil {
		t.Error("no mount of /: want an error")
	}
}

func TestFileSystemNames(t *testing.T) {
	cases := []struct {
		magic  int64
		name   string
		memory bool
	}{
		{0x01021994, "tmpfs", true},
		{0x858458f6, "ramfs", true},
		{0x9123683e, "btrfs", false},
		{0xef53, "ext4", false},
		{0x58465342, "xfs", false},
		{0x2fc12fc1, "zfs", false},
		{0x12345678, "0x12345678", false},
	}
	for _, c := range cases {
		fs := fileSystem(c.magic)
		if fs.Name != c.name || fs.Memory != c.memory {
			t.Errorf("magic %#x = %+v, want %s memory=%t", c.magic, fs, c.name, c.memory)
		}
	}
}

func TestFileSystemOfShm(t *testing.T) {
	fs, err := FileSystemOf("/dev/shm")
	if err != nil {
		t.Skipf("no /dev/shm here: %v", err)
	}
	if !fs.Memory {
		t.Errorf("/dev/shm = %+v, want a memory file system", fs)
	}
}

func TestParseTailscaleStatus(t *testing.T) {
	ts, err := ParseTailscaleStatus([]byte(`{"BackendState":"Running","Self":{"HostName":"broker-pi","DNSName":"broker-pi.tailnet.ts.net.","TailscaleIPs":["100.64.0.12","fd7a:115c:a1e0::1"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Tailscale{Name: "broker-pi.tailnet.ts.net", Addresses: []string{"100.64.0.12", "fd7a:115c:a1e0::1"}}
	if !reflect.DeepEqual(ts, want) {
		t.Errorf("got %+v, want %+v", ts, want)
	}
	if _, err := ParseTailscaleStatus([]byte(`{"BackendState":"Stopped","Self":{"DNSName":"x."}}`)); err == nil {
		t.Error("a stopped Tailscale: want an error")
	}
}

func TestParseTailscaleSSH(t *testing.T) {
	on, err := ParseTailscaleSSH([]byte(`{"RunSSH": true, "WantRunning": true}`))
	if err != nil || !on {
		t.Errorf("RunSSH true = %t, %v", on, err)
	}
	on, err = ParseTailscaleSSH([]byte(`{"WantRunning": true}`))
	if err != nil || on {
		t.Errorf("no RunSSH = %t, %v", on, err)
	}
}

func TestLocalAddresses(t *testing.T) {
	addrs := []net.Addr{
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("2001:db8::5"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("192.168.1.40"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)},
	}
	if got, want := localAddresses(addrs), []string{"192.168.1.40", "2001:db8::5"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCountKeys(t *testing.T) {
	keys := "# my keys\n\nssh-ed25519 AAAA one\n  \nssh-rsa AAAA two\n"
	if n := CountKeys(strings.NewReader(keys)); n != 2 {
		t.Errorf("CountKeys = %d, want 2", n)
	}
}

// Ubuntu starts its SSH server from ssh.socket: the service is inactive
// until the first connection, but port 22 listens.
func TestSSHRunningSeesASocket(t *testing.T) {
	for _, unit := range []string{"ssh.socket", "sshd.socket", "ssh.service", "sshd.service"} {
		h := Host{Run: &fakeRunner{answers: map[string]fakeAnswer{
			"systemctl is-active " + unit: {out: []byte("active\n")},
		}}}
		if on, err := h.SSHRunning(context.Background()); !on || err != nil {
			t.Errorf("%s active: got %v, %v", unit, on, err)
		}
	}
	h := Host{Run: &fakeRunner{}}
	if on, err := h.SSHRunning(context.Background()); on || err != nil {
		t.Errorf("no unit: got %v, %v", on, err)
	}
}

// root reads the file in a home it does not trust: a link to another file
// counts nothing, and a FIFO does not block doctor.
func TestAuthorizedKeysOpensOnlyAFile(t *testing.T) {
	home := t.TempDir()
	ssh := filepath.Join(home, ".ssh")
	if err := os.Mkdir(ssh, 0o700); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(ssh, "authorized_keys")
	other := filepath.Join(home, "other")
	if err := os.WriteFile(other, []byte("ssh-ed25519 AAAA one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, keys); err != nil {
		t.Fatal(err)
	}
	if n := AuthorizedKeys(home); n != 0 {
		t.Errorf("a link: %d keys, want 0", n)
	}
	if err := os.Remove(keys); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(keys, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- AuthorizedKeys(home) }()
	select {
	case n := <-done:
		if n != 0 {
			t.Errorf("a FIFO: %d keys, want 0", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a FIFO blocks AuthorizedKeys")
	}
	if err := os.Remove(keys); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, keys); err != nil {
		t.Fatal(err)
	}
	if n := AuthorizedKeys(home); n != 1 {
		t.Errorf("a file: %d keys, want 1", n)
	}
}
