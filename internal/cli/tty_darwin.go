package cli

import "syscall"

// The ioctl requests that read and set the terminal attributes.
const (
	ioctlGetTermios = syscall.TIOCGETA
	ioctlSetTermios = syscall.TIOCSETA
)
