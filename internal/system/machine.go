package system

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// tpmCheckName names the throwaway credential of the TPM check.
const tpmCheckName = "aeat-tpm-check"

const tpmCheckBytes = 32

// TPM checks the TPM2 chip with a round trip: it encrypts a random value
// with the TPM only and decrypts it again. systemd-analyze has-tpm2 is not
// used: it says "partial" for a TPM that works.
func (h Host) TPM(ctx context.Context) error {
	value := make([]byte, tpmCheckBytes)
	if _, err := rand.Read(value); err != nil {
		return err
	}
	sealed, err := h.Run.Run(ctx, value, "systemd-creds", "encrypt", "--with-key=tpm2", "--name="+tpmCheckName, "-", "-")
	if err != nil {
		return fmt.Errorf("encrypt with the TPM: %w", err)
	}
	opened, err := h.Run.Run(ctx, sealed, "systemd-creds", "decrypt", "--name="+tpmCheckName, "-", "-")
	if err != nil {
		return fmt.Errorf("decrypt with the TPM: %w", err)
	}
	if !bytes.Equal(opened, value) {
		return errors.New("the TPM gave back another value")
	}
	return nil
}

const systemdPrefix = "systemd "

// SystemdVersion is the version of the systemd of this machine.
func (h Host) SystemdVersion(ctx context.Context) (int, error) {
	out, err := h.Run.Run(ctx, nil, "systemctl", "--version")
	if err != nil {
		return 0, err
	}
	return ParseSystemdVersion(string(out))
}

// ParseSystemdVersion reads the first line of systemctl --version:
// "systemd 257 (257.5-1-arch)".
func ParseSystemdVersion(out string) (int, error) {
	first, _, _ := strings.Cut(out, "\n")
	rest, ok := strings.CutPrefix(first, systemdPrefix)
	if !ok {
		return 0, fmt.Errorf("not a systemd version: %q", first)
	}
	field, _, _ := strings.Cut(rest, " ")
	v, err := strconv.Atoi(field)
	if err != nil {
		return 0, fmt.Errorf("not a systemd version: %q", first)
	}
	return v, nil
}

// Encryption says whether the root file system is on dm-crypt.
type Encryption struct {
	Known     bool   // the device of / was found
	Encrypted bool   // a dm-crypt device is under /
	FSType    string // ext4, btrfs, overlay…
	Source    string // the source of the mount
}

// dmCryptPrefix starts the dm/uuid of a dm-crypt device (CRYPT-LUKS2-…).
const dmCryptPrefix = "CRYPT-"

// maxDeviceDepth bounds the walk down the slaves of a device.
const maxDeviceDepth = 8

// RootEncryption finds the device of / in mountinfo and looks for a
// dm-crypt device in it or below it (LVM on LUKS), in the sysfs tree at
// sys. stat gives the MAJ:MIN of a device path, for the file systems that
// show an anonymous device in mountinfo, such as btrfs.
func RootEncryption(mountinfo io.Reader, sys string, stat func(path string) (string, error)) (Encryption, error) {
	var e Encryption
	var dev string
	found := false
	sc := bufio.NewScanner(mountinfo)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		sep := -1
		for i, s := range f {
			if s == "-" {
				sep = i
				break
			}
		}
		if sep < 5 || len(f) < sep+3 || f[4] != "/" {
			continue
		}
		found, dev = true, f[2]
		e = Encryption{FSType: f[sep+1], Source: f[sep+2]}
	}
	if err := sc.Err(); err != nil {
		return e, err
	}
	if !found {
		return e, errors.New("no mount of / in mountinfo")
	}
	if strings.HasPrefix(dev, "0:") {
		dev = ""
		if strings.HasPrefix(e.Source, "/dev/") {
			if d, err := stat(e.Source); err == nil {
				dev = d
			}
		}
	}
	if dev == "" {
		return e, nil
	}
	dir := filepath.Join(sys, "dev", "block", dev)
	if _, err := os.Stat(dir); err != nil {
		return e, nil
	}
	e.Known = true
	e.Encrypted = cryptBelow(dir, 0)
	return e, nil
}

func cryptBelow(dir string, depth int) bool {
	if depth > maxDeviceDepth {
		return false
	}
	if uuid, err := os.ReadFile(filepath.Join(dir, "dm", "uuid")); err == nil && strings.HasPrefix(string(uuid), dmCryptPrefix) {
		return true
	}
	slaves, err := os.ReadDir(filepath.Join(dir, "slaves"))
	if err != nil {
		return false
	}
	for _, s := range slaves {
		if cryptBelow(filepath.Join(dir, "slaves", s.Name()), depth+1) {
			return true
		}
	}
	return false
}

// RootEncryptionHere checks the root file system of this machine.
func RootEncryptionHere() (Encryption, error) {
	f, err := os.Open(MountInfoFile)
	if err != nil {
		return Encryption{}, err
	}
	defer f.Close()
	return RootEncryption(f, SysRoot, deviceNumber)
}

// deviceNumber is the MAJ:MIN of a block device file.
func deviceNumber(path string) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return "", err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFBLK {
		return "", fmt.Errorf("%s is not a block device", path)
	}
	return fmt.Sprintf("%d:%d", major(uint64(st.Rdev)), minor(uint64(st.Rdev))), nil
}

func major(dev uint64) uint64 { return (dev>>8)&0xfff | (dev>>32)&^0xfff }
func minor(dev uint64) uint64 { return dev&0xff | (dev>>12)&^0xff }

// FileSystem names a file system type.
type FileSystem struct {
	Name   string
	Memory bool // tmpfs or ramfs: a file there never reaches the disk
}

// Magic numbers of statfs(2), from linux/magic.h.
var fileSystems = map[int64]FileSystem{
	0x01021994: {"tmpfs", true},
	0x858458f6: {"ramfs", true},
	0x9123683e: {"btrfs", false},
	0xef53:     {"ext4", false},
	0x58465342: {"xfs", false},
	0x2fc12fc1: {"zfs", false},
	0xf2f52010: {"f2fs", false},
	0xca451a4e: {"bcachefs", false},
	0x794c7630: {"overlay", false},
	0x4d44:     {"vfat", false},
	0x5346544e: {"ntfs", false},
	0x6969:     {"nfs", false},
	0x65735546: {"fuse", false},
	0x3153464a: {"jfs", false},
}

func fileSystem(magic int64) FileSystem {
	if fs, ok := fileSystems[magic]; ok {
		return fs
	}
	return FileSystem{Name: fmt.Sprintf("%#x", magic)}
}
