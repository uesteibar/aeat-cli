//go:build !aeattesthook

package tpmkey

import "testing"

// A release build opens the TPM of the machine, whatever the caller's
// environment names.
func TestReleaseDeviceIgnoresTheEnvironment(t *testing.T) {
	for _, v := range []string{"", "swtpm:path=/tmp/sock", "/tmp/tpm", "device:/tmp/tpm"} {
		d, err := DeviceFromEnv(func(string) string { return v })
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if d != (Device{Path: DefaultDevice}) {
			t.Errorf("%s=%q gives %+v, want %s", EnvDevice, v, d, DefaultDevice)
		}
	}
}
