//go:build linux

package memory

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

// LinuxReader reads /proc/meminfo and /proc/pressure/memory. Both files are
// injectable so a test holds its own table.
type LinuxReader struct {
	ReadFile func(string) ([]byte, error)
}

// NewLinuxReader returns the real reader.
func NewLinuxReader() *LinuxReader { return &LinuxReader{ReadFile: os.ReadFile} }

// ReadHost parses meminfo in kB and the memory pressure's some avg10. A missing
// or unreadable meminfo is an error; a missing pressure file reads unknown.
func (r *LinuxReader) ReadHost() (Host, error) {
	raw, err := r.ReadFile("/proc/meminfo")
	if err != nil {
		return Host{}, err
	}
	values := map[string]int64{}
	for _, line := range strings.Split(string(raw), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && fields[1] != "kB" {
			continue
		}
		values[key] = n * 1024
	}
	total, ok := values["MemTotal"]
	if !ok || total <= 0 {
		return Host{}, errors.New("meminfo has no MemTotal")
	}
	available, ok := values["MemAvailable"]
	if !ok {
		available = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	if available < 0 {
		available = 0
	}
	if available > total {
		available = total
	}
	swapTotal := values["SwapTotal"]
	swapUsed := swapTotal - values["SwapFree"]
	if swapUsed < 0 {
		swapUsed = 0
	}
	compressed, hasCompressed := values["Compressed"]
	host := Host{
		Total: total, Used: total - available, Available: available,
		SwapTotal: swapTotal, SwapUsed: swapUsed,
		Compressed: compressed, CompressedKnown: hasCompressed,
		Pressure: "unknown",
	}
	if pressure, err := r.ReadFile("/proc/pressure/memory"); err == nil {
		if level, ok := parsePressure(string(pressure)); ok {
			host.Pressure = level
		}
	}
	return host, nil
}

// parsePressure reads the some avg10 value from /proc/pressure/memory.
func parsePressure(body string) (string, bool) {
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "some" {
			continue
		}
		for _, f := range fields[1:] {
			value, ok := strings.CutPrefix(f, "avg10=")
			if !ok {
				continue
			}
			v, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return "", false
			}
			return pressureFromAvg10(v), true
		}
	}
	return "", false
}
