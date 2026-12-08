//go:build darwin

package memory

import (
	"strings"

	"golang.org/x/sys/unix"
)

// DarwinLister lists processes from the kernel proc list. It reads the
// executable basename (P_comm), the numeric uid and the resident size the
// kernel reports; it never asks for KERN_PROCARGS, a command line, an
// environment or a working directory.
type DarwinLister struct {
	Kinfo func() ([]unix.KinfoProc, error)
}

// NewDarwinLister returns the real lister.
func NewDarwinLister() *DarwinLister {
	return &DarwinLister{Kinfo: func() ([]unix.KinfoProc, error) {
		return unix.SysctlKinfoProcSlice("kern.proc.all")
	}}
}

// Processes lists every process the kernel reports. An entry with no basename
// is skipped.
func (l *DarwinLister) Processes() ([]Process, error) {
	procs, err := l.Kinfo()
	if err != nil {
		return nil, err
	}
	out := make([]Process, 0, len(procs))
	for i := range procs {
		p := &procs[i]
		if p.Proc.P_pid <= 0 {
			continue
		}
		base := strings.TrimSpace(string(p.Proc.P_comm[:]))
		if base == "" {
			continue
		}
		var rss int64
		if p.Proc.P_ru != nil && p.Proc.P_ru.Maxrss > 0 {
			rss = p.Proc.P_ru.Maxrss
		}
		out = append(out, Process{Base: base, UID: int(p.Eproc.Ucred.Uid), RSS: rss})
	}
	return out, nil
}
