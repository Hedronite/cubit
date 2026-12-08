//go:build darwin

package memory

// NewHostReader returns the platform host reader.
func NewHostReader() HostReader { return NewDarwinReader() }

// NewProcessLister returns the platform owner-attribution lister.
func NewProcessLister() ProcessLister { return NewDarwinLister() }
