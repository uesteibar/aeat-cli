//go:build aeattesthook

package tpmkey

import (
	"fmt"
	"strings"
)

const (
	deviceAuto   = "auto"
	prefixDevice = "device:"
	prefixSwtpm  = "swtpm:"
	swtpmPath    = "path="
)

// ParseDevice reads a value of SYSTEMD_TPM2_DEVICE: empty or "auto" is
// the TPM of the machine, a path is a device, "device:PATH" too, and
// "swtpm:path=SOCKET" is swtpm.
func ParseDevice(v string) (Device, error) {
	switch {
	case v == "" || v == deviceAuto:
		return Device{Path: DefaultDevice}, nil
	case strings.HasPrefix(v, "/"):
		return Device{Path: v}, nil
	case strings.HasPrefix(v, prefixDevice):
		return Device{Path: strings.TrimPrefix(v, prefixDevice)}, nil
	case strings.HasPrefix(v, prefixSwtpm):
		for _, opt := range strings.Split(strings.TrimPrefix(v, prefixSwtpm), ",") {
			if p, ok := strings.CutPrefix(opt, swtpmPath); ok && p != "" {
				return Device{Path: p, Socket: true}, nil
			}
		}
	}
	return Device{}, fmt.Errorf("tpm: %s=%q is not a TPM this program can open", EnvDevice, v)
}

// DeviceFromEnv is the device that getenv names.
func DeviceFromEnv(getenv func(string) string) (Device, error) {
	return ParseDevice(getenv(EnvDevice))
}
