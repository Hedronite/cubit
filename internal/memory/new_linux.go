//go:build linux

package memory

// NewHostReader returns the platform host reader.
func NewHostReader() HostReader { return NewLinuxReader() }

// NewProcessLister returns the platform owner-attribution lister.
func NewProcessLister() ProcessLister { return NewLinuxLister() }
