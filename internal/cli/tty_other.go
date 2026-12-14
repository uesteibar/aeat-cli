//go:build !linux && !darwin

package cli

import (
	"errors"
	"os"
)

// noEcho is not there outside Linux and macOS: setup runs only there, and
// a password is never read with echo.
func noEcho(*os.File) (func(), error) {
	return nil, errors.New("no echo control on this system")
}

// isTerminal is false outside Linux and macOS, so setup keeps the line
// front end.
func isTerminal(*os.File) bool { return false }

// termWidth does not know the width outside Linux and macOS.
func termWidth(*os.File) int { return 0 }
