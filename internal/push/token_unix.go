//go:build unix

package push

import (
	"errors"
	"os"
	"syscall"
)

// openToken opens the token file without following a symlink and without
// blocking on a FIFO, so a non-regular file is refused promptly by the
// descriptor check rather than waited on.
func openToken(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the operator names the token file
}

// isSymlink says whether the open was refused because the path is a symlink.
func isSymlink(err error) bool { return errors.Is(err, syscall.ELOOP) }
