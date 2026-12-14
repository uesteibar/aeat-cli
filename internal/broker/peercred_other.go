//go:build !linux && !darwin

package broker

import (
	"errors"
	"net"
)

// The broker runs on Linux and macOS only. Other systems build the package
// for the CLI, which runs there as a remote caller.
func peerCred(*net.UnixConn) (uint32, int32, error) {
	return 0, 0, errors.New("broker: peer credentials need Linux or macOS")
}

func processName(int32) string { return "" }
