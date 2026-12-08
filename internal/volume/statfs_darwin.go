//go:build darwin

package volume

import (
	"math"
	"syscall"
)

// StatfsUnix is the platform reader: syscall statfs, no CGO. It reads metadata
// for the filesystem holding path and never opens the path.
func StatfsUnix(path string) (Statfs, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Statfs{}, err
	}
	bsize := uint64(st.Bsize)
	return Statfs{
		Total:     fsBytesDarwin(st.Blocks, bsize),
		Free:      fsBytesDarwin(st.Bfree, bsize),
		Available: fsBytesDarwin(st.Bavail, bsize),
	}, nil
}

// fsBytesDarwin multiplies a block count by the block size, saturating at
// MaxInt64 rather than wrapping.
func fsBytesDarwin(blocks, bsize uint64) int64 {
	if bsize == 0 {
		return 0
	}
	if blocks > uint64(math.MaxInt64)/bsize {
		return math.MaxInt64
	}
	return int64(blocks * bsize) //nolint:gosec // guarded above by MaxInt64
}
