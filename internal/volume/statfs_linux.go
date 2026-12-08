//go:build linux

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
	return Statfs{
		Total:     fsBytesLinux(st.Blocks, st.Bsize),
		Free:      fsBytesLinux(st.Bfree, st.Bsize),
		Available: fsBytesLinux(st.Bavail, st.Bsize),
	}, nil
}

// fsBytesLinux multiplies a block count by the block size, saturating at
// MaxInt64 rather than wrapping. A real filesystem is far below that bound.
func fsBytesLinux(blocks uint64, bsize int64) int64 {
	if bsize <= 0 {
		return 0
	}
	maxBlocks := uint64(math.MaxInt64) / uint64(bsize)
	if blocks > maxBlocks {
		return math.MaxInt64
	}
	return int64(blocks) * bsize //nolint:gosec // bounded above by MaxInt64
}
