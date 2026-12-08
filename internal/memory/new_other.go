//go:build !linux && !darwin

package memory

import "errors"

var errUnsupported = errors.New("host memory collection is not implemented on this platform")

type unsupportedReader struct{}

func (unsupportedReader) ReadHost() (Host, error) { return Host{}, errUnsupported }

type unsupportedLister struct{}

func (unsupportedLister) Processes() ([]Process, error) { return nil, errUnsupported }

// NewHostReader returns a reader that reports an error on this platform.
func NewHostReader() HostReader { return unsupportedReader{} }

// NewProcessLister returns a lister that reports an error on this platform.
func NewProcessLister() ProcessLister { return unsupportedLister{} }
