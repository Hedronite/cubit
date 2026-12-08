//go:build linux

package memory

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// LinuxLister lists processes from a proc filesystem. It reads /proc/<pid>/comm
// (the executable basename), /proc/<pid>/statm (numeric page counts) and the
// directory entry's uid. It never opens cmdline, environ, cwd or any other
// per-process file.
type LinuxLister struct {
	Root     string
	ReadDir  func(string) ([]os.DirEntry, error)
	ReadFile func(string) ([]byte, error)
	Stat     func(string) (os.FileInfo, error)
	PageSize int
}

// NewLinuxLister returns the real lister, on /proc and the host page size.
func NewLinuxLister() *LinuxLister {
	return &LinuxLister{Root: "/proc", ReadDir: os.ReadDir, ReadFile: os.ReadFile, Stat: os.Stat, PageSize: os.Getpagesize()}
}

// Processes lists every numeric pid it can read. An entry that vanished or
// cannot be read is skipped: the process set moves under a live scan.
func (l *LinuxLister) Processes() ([]Process, error) {
	entries, err := l.ReadDir(l.Root)
	if err != nil {
		return nil, err
	}
	page := l.PageSize
	if page <= 0 {
		page = os.Getpagesize()
	}
	out := make([]Process, 0, len(entries))
	for _, entry := range entries {
		pid := entry.Name()
		if pid == "" || strings.Trim(pid, "0123456789") != "" {
			continue
		}
		dir := l.Root + "/" + pid
		comm, err := l.ReadFile(dir + "/comm")
		if err != nil {
			continue
		}
		statm, err := l.ReadFile(dir + "/statm")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(statm))
		if len(fields) < 2 {
			continue
		}
		pages, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || pages < 0 {
			continue
		}
		fi, err := l.Stat(dir)
		if err != nil {
			continue
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		base := strings.TrimSpace(string(comm))
		if base == "" {
			continue
		}
		pidNum, err := strconv.Atoi(pid)
		if err != nil {
			continue
		}
		out = append(out, Process{PID: pidNum, Base: base, UID: int(st.Uid), RSS: pages * int64(page)})
	}
	return out, nil
}
