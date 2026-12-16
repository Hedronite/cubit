//go:build darwin

package memory

import (
	"encoding/binary"
	"errors"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// DarwinReader reads host memory with sysctl only: hw.memsize, the vm page
// counters, vm.swapusage and the kernel pressure level. Every call is
// injectable, so a test holds its own table.
type DarwinReader struct {
	SysctlRaw    func(string, ...int) ([]byte, error)
	SysctlUint64 func(string, ...int) (uint64, error)
	PageSize     func() int
}

// NewDarwinReader returns the real reader.
func NewDarwinReader() *DarwinReader {
	return &DarwinReader{SysctlRaw: unix.SysctlRaw, SysctlUint64: unix.SysctlUint64, PageSize: os.Getpagesize}
}

// ReadHost reads total memory, the page counters and swap. A missing pressure
// level reads unknown, as does a level outside the kernel's four values.
func (r *DarwinReader) ReadHost() (Host, error) {
	total, err := r.SysctlUint64("hw.memsize")
	if err != nil || total == 0 {
		return Host{}, errors.New("hw.memsize is unavailable")
	}
	page := int64(r.PageSize())
	if page <= 0 {
		return Host{}, errors.New("page size is unavailable")
	}
	free := r.pageCount("vm.page_free_count")
	free += r.pageCount("vm.page_speculative_count")
	free += r.pageCount("vm.page_purgeable_count")
	limit := int64FromUint(total)
	available := min(free*page, limit)
	host := Host{
		Total: limit, Available: available, Used: limit - available,
		Pressure: "unknown",
	}
	r.readSwap(&host)
	r.readPressure(&host)
	return host, nil
}

// pageCount reads one page counter, returning 0 when the sysctl is absent or
// not a four- or eight-byte integer.
func (r *DarwinReader) pageCount(name string) int64 {
	raw, err := r.SysctlRaw(name)
	if err != nil {
		return 0
	}
	n, ok := sysctlUint(raw)
	if !ok {
		return 0
	}
	return int64FromUint(n)
}

// readSwap fills the swap total and used bytes when vm.swapusage is readable.
func (r *DarwinReader) readSwap(host *Host) {
	swap, err := r.SysctlRaw("vm.swapusage")
	if err != nil || len(swap) < 24 {
		return
	}
	host.SwapTotal = int64FromUint(binary.LittleEndian.Uint64(swap[0:8]))
	host.SwapUsed = int64FromUint(binary.LittleEndian.Uint64(swap[16:24]))
}

// readPressure sets the kernel memory pressure level when it is readable.
func (r *DarwinReader) readPressure(host *Host) {
	level, err := r.SysctlRaw("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return
	}
	if n, ok := sysctlInt32(level); ok {
		host.Pressure = darwinPressure(n)
	}
}

// sysctlUint decodes a four- or eight-byte sysctl integer.
func sysctlUint(raw []byte) (uint64, bool) {
	switch len(raw) {
	case 4:
		return uint64(binary.LittleEndian.Uint32(raw)), true
	case 8:
		return binary.LittleEndian.Uint64(raw), true
	}
	return 0, false
}

// sysctlInt32 decodes a four- or eight-byte sysctl integer into an int32,
// reporting false rather than wrapping a value outside the range.
func sysctlInt32(raw []byte) (int32, bool) {
	n, ok := sysctlUint(raw)
	if !ok || n > math.MaxInt32 {
		return 0, false
	}
	return int32(n), true
}

// int64FromUint saturates a sysctl byte count at MaxInt64 instead of wrapping.
func int64FromUint(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// darwinPressure maps kern.memorystatus_vm_pressure_level: 1 normal, 2 warning,
// 4 critical. Anything else is unknown.
func darwinPressure(level int32) string {
	switch level {
	case 1:
		return "normal"
	case 2:
		return "warn"
	case 4:
		return "critical"
	}
	return "unknown"
}
