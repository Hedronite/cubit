//go:build darwin

//tops:unsafe

package memory

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Darwin proc_info call and per-pid task-info flavor, from <sys/proc_info.h>.
const (
	procInfoCallPIDInfo = 2
	procPIDTaskInfo     = 4
	procTaskInfoSize    = 96 // struct proc_taskinfo
	residentOffset      = 8  // pti_resident_size, after pti_virtual_size
)

// DarwinLister lists processes from the kernel proc list and reads each pid's
// resident size with a proc_info syscall. It reads the executable basename
// (P_comm, cut at its first NUL), the numeric uid and the kernel task info; it
// never asks for KERN_PROCARGS, a command line, an environment or a working
// directory.
type DarwinLister struct {
	Kinfo    func() ([]unix.KinfoProc, error)
	Resident func(pid int) (int64, error)
	partial  bool
}

// NewDarwinLister returns the real lister.
func NewDarwinLister() *DarwinLister {
	return &DarwinLister{
		Kinfo: func() ([]unix.KinfoProc, error) {
			return unix.SysctlKinfoProcSlice("kern.proc.all")
		},
		Resident: procResident,
	}
}

// Partial reports whether any process could not be read in the last call.
func (l *DarwinLister) Partial() bool { return l.partial }

// Processes lists every process the kernel reports. A process that exited or
// that this user may not inspect is skipped and marks the result partial; an
// accessible process is attributed even when others are not.
func (l *DarwinLister) Processes() ([]Process, error) {
	l.partial = false
	procs, err := l.Kinfo()
	if err != nil {
		return nil, err
	}
	out := make([]Process, 0, len(procs))
	for i := range procs {
		p := &procs[i]
		pid := int(p.Proc.P_pid)
		if pid <= 0 {
			continue
		}
		base := commBasename(p.Proc.P_comm[:])
		if base == "" {
			continue
		}
		rss, err := l.Resident(pid)
		if err != nil {
			l.partial = true
			continue
		}
		out = append(out, Process{PID: pid, Base: base, UID: int(p.Eproc.Ucred.Uid), RSS: rss})
	}
	return out, nil
}

// commBasename cuts P_comm at its first NUL and trims the result. The kernel
// buffer can hold bytes after the terminator from an earlier process.
func commBasename(raw []byte) string {
	if i := bytes.IndexByte(raw, 0); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(string(raw))
}

// procResident reads pti_resident_size for pid with the proc_info syscall,
// CGO-free and without executing anything.
func procResident(pid int) (int64, error) {
	var info [procTaskInfoSize]byte
	n, _, errno := unix.Syscall6(
		unix.SYS_PROC_INFO, //nolint:staticcheck // the raw proc_info syscall is the CGO-free route; x/sys has no wrapper

		uintptr(procInfoCallPIDInfo),
		uintptr(pid),
		uintptr(procPIDTaskInfo),
		0,
		// SAFETY: info is a fixed local array; &info[0] points to len(info) writable bytes passed to the proc_info syscall.
		uintptr(unsafe.Pointer(&info[0])), //nolint:gosec // a fixed local buffer passed to proc_info
		uintptr(len(info)),
	)
	if errno != 0 {
		return 0, errno
	}
	if int(n) < residentOffset+8 {
		return 0, errors.New("proc_info returned a short task info")
	}
	return int64FromUint(binary.LittleEndian.Uint64(info[residentOffset : residentOffset+8])), nil
}
