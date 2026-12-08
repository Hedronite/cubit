//go:build unix

package volume

import "syscall"

// StatfsUnix is the platform reader: syscall statfs, no CGO. It reads metadata
// for the filesystem holding path and never opens the path.
func StatfsUnix(path string) (Statfs, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Statfs{}, err
	}
	bsize := int64(st.Bsize)
	return Statfs{
		Total:     int64(st.Blocks) * bsize,
		Free:      int64(st.Bfree) * bsize,
		Available: int64(st.Bavail) * bsize,
	}, nil
}
