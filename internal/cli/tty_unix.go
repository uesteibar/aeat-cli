//go:build linux || darwin

package cli

import (
	"os"
	"syscall"
	"unsafe"
)

// noEcho turns off the echo of the terminal and returns the function that
// turns it back on.
func noEcho(f *os.File) (func(), error) {
	fd := f.Fd()
	var old syscall.Termios
	if err := termios(fd, ioctlGetTermios, &old); err != nil {
		return nil, err
	}
	t := old
	t.Lflag &^= syscall.ECHO
	if err := termios(fd, ioctlSetTermios, &t); err != nil {
		return nil, err
	}
	return func() { termios(fd, ioctlSetTermios, &old) }, nil
}

// isTerminal tells whether f is a terminal.
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	return termios(f.Fd(), ioctlGetTermios, &t) == nil
}

// termWidth is the number of columns of the terminal f, or 0 when it does
// not say.
func termWidth(f *os.File) int {
	var size struct{ rows, cols, x, y uint16 }
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 {
		return 0
	}
	return int(size.cols)
}

func termios(fd, request uintptr, t *syscall.Termios) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(t))); errno != 0 {
		return errno
	}
	return nil
}
