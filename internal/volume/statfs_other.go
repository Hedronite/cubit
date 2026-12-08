//go:build !linux && !darwin

package volume

import "errors"

// ErrUnsupported means this platform has no statfs reader.
var ErrUnsupported = errors.New("statfs is not available on this platform")

// StatfsUnix is unavailable here; a configured volume reads unobservable.
func StatfsUnix(string) (Statfs, error) { return Statfs{}, ErrUnsupported }
