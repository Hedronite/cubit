//go:build unix

package push

import (
	"os"
	"syscall"
)

// openToken opens the token file without following a symlink, so the file that
// was checked is the file that is read.
func openToken(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // the operator names the token file
}
