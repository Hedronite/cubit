//go:build unix

package context

import (
	"os"
	"syscall"
)

// openCounter opens a counter file once without following a final symlink and
// without blocking on a FIFO, so the descriptor check can refuse a
// non-regular file promptly.
func openCounter(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the operator names the counter file
}
