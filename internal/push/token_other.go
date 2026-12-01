//go:build !unix

package push

import "os"

// openToken opens the token file. A platform without O_NOFOLLOW still checks the
// descriptor it reads; a FIFO is refused by that check.
func openToken(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY, 0) //nolint:gosec // the operator names the token file
}

// isSymlink cannot be told from the open error on this platform.
func isSymlink(error) bool { return false }
