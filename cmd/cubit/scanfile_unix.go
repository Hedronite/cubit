//go:build unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// openScanFile opens --from-scan without following a symlink and without
// blocking on a FIFO, so a non-regular file is refused promptly by the
// descriptor check rather than waited on.
func openScanFile(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the operator names the scan file
}

// scanFileSymlink says whether the open was refused because the path is a symlink.
func scanFileSymlink(err error) bool { return errors.Is(err, syscall.ELOOP) }
