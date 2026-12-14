package broker

import (
	"bytes"
	"errors"
	"net"
	"syscall"
	"unsafe"
)

// Socket options of the local domain on macOS (sys/un.h).
const (
	solLocal      = 0 // SOL_LOCAL
	localPeerCred = 1 // LOCAL_PEERCRED: a struct xucred
	localPeerPID  = 2 // LOCAL_PEERPID
	xucredVersion = 0 // XUCRED_VERSION
	xucredGroups  = 16
)

// xucred is struct xucred of sys/ucred.h.
type xucred struct {
	version uint32
	uid     uint32
	ngroups int16
	_       int16
	groups  [xucredGroups]uint32
}

// peerCred returns the user and the process at the other end of c, as the
// kernel recorded them when it connected (LOCAL_PEERCRED, LOCAL_PEERPID).
func peerCred(c *net.UnixConn) (uid uint32, pid int32, err error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var cred xucred
	var credErr error
	var p int
	if err := raw.Control(func(fd uintptr) {
		size := uint32(unsafe.Sizeof(cred))
		_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, solLocal, localPeerCred,
			uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&size)), 0)
		if errno != 0 {
			credErr = errno
			return
		}
		p, credErr = syscall.GetsockoptInt(int(fd), solLocal, localPeerPID)
	}); err != nil {
		return 0, 0, err
	}
	if credErr != nil {
		return 0, 0, credErr
	}
	if cred.version != xucredVersion {
		return 0, 0, errors.New("broker: unknown xucred version")
	}
	return cred.uid, int32(p), nil
}

// The sysctl that reads one process: CTL_KERN, KERN_PROC, KERN_PROC_PID.
const (
	ctlKern     = 1
	kernProc    = 14
	kernProcPID = 1
	// kinfoProcSize is sizeof(struct kinfo_proc) on 64-bit macOS, and
	// commOffset the offset of kp_proc.p_comm in it.
	kinfoProcSize = 648
	commOffset    = 243
	commSize      = 17 // MAXCOMLEN + 1
)

// processName is the command name of pid, for the audit log. It is what
// the process says of itself: a hint, not an identity.
func processName(pid int32) string {
	mib := [4]int32{ctlKern, kernProc, kernProcPID, pid}
	buf := make([]byte, kinfoProcSize)
	size := uintptr(len(buf))
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)
	if errno != 0 || size < commOffset+commSize {
		return ""
	}
	comm := buf[commOffset : commOffset+commSize]
	if i := bytes.IndexByte(comm, 0); i >= 0 {
		comm = comm[:i]
	}
	return string(comm)
}
