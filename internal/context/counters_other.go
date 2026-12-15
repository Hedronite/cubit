//go:build !unix

package context

import "os"

// openCounter opens a counter file once. A platform without O_NOFOLLOW still
// checks the opened descriptor before reading; a FIFO or other non-regular file
// is refused by that check.
func openCounter(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY, 0) //nolint:gosec // the operator names the counter file
}
