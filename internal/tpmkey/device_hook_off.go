//go:build !aeattesthook

package tpmkey

// DeviceFromEnv is the TPM of the machine: a release build reads no
// environment for it.
func DeviceFromEnv(func(string) string) (Device, error) {
	return Device{Path: DefaultDevice}, nil
}
