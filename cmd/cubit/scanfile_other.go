//go:build !unix

package main

import "os"

// openScanFile opens --from-scan. A platform without O_NOFOLLOW still refuses a
// non-regular descriptor, but cannot tell a symlink from the open error.
func openScanFile(file string) (*os.File, error) {
	return os.OpenFile(file, os.O_RDONLY, 0) //nolint:gosec // the operator names the scan file
}

// scanFileSymlink cannot be told from the open error on this platform.
func scanFileSymlink(error) bool { return false }
