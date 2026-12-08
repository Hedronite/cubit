// Package memory reads host RAM, swap, compression and pressure, and attributes
// resident bytes to configured owner slugs. It reads executable basenames and
// numeric uids only: never cmdline, argv, environ, anywhere, or a process cwd,
// and never a Darwin KERN_PROCARGS value. A basename with no entry in owner_map
// is folded into "other" and never reported itself.
package memory

import "sort"

// Host is one host memory reading.
type Host struct {
	Total      int64
	Used       int64
	Available  int64
	SwapTotal  int64
	SwapUsed   int64
	Compressed int64
	// CompressedKnown is false when the OS does not expose a compressor count;
	// the gauge is then not emitted rather than reading as zero.
	CompressedKnown bool
	// Pressure is one of normal, warn, critical or unknown.
	Pressure string
}

// HostReader reads host memory. The platform readers satisfy it; a test may
// inject a table.
type HostReader interface{ ReadHost() (Host, error) }

// Process is the only process data this package may hold: executable basename,
// numeric uid and resident bytes.
type Process struct {
	PID  int
	Base string
	UID  int
	RSS  int64
}

// ProcessLister lists processes. Implementations read comm/statm metadata or
// the kernel proc list, never a command line, environment or working directory.
type ProcessLister interface{ Processes() ([]Process, error) }

// PartialLister reports whether some processes could not be read during the
// last Processes call, for example because they exited or belonged to another
// user. The attribution then carries the "partial" warning.
type PartialLister interface{ Partial() bool }

// OwnerUsage is resident bytes attributed to one declared owner slug.
type OwnerUsage struct {
	Owner string
	Used  int64
}

// Snapshot is one memory reading plus the optional owner attribution.
type Snapshot struct {
	Host
	Observed bool
	// OwnersObserved is false when owner attribution was asked for but no
	// process yielded a resident size; the caller reports that explicitly.
	OwnersObserved bool
	Warnings       []string
	OwnerWarnings  []string
	Owners         []OwnerUsage
}

// Collect reads host memory and, when topN is positive and a lister is given,
// attributes resident bytes through ownerMap. Every unmapped basename, and any
// declared owner beyond the top N, is folded into "other"; a basename with no
// entry is never emitted. Owners sort by bytes descending, then slug.
func Collect(reader HostReader, lister ProcessLister, topN int, ownerMap map[string]string) Snapshot {
	if reader == nil {
		return Snapshot{Observed: false, Warnings: []string{"unobservable"}}
	}
	host, err := reader.ReadHost()
	if err != nil {
		return Snapshot{Observed: false, Warnings: []string{"unobservable"}}
	}
	out := Snapshot{Host: host, Observed: true, Warnings: []string{}}
	if out.Pressure == "" {
		out.Pressure = "unknown"
	}
	if topN <= 0 || lister == nil {
		return out
	}
	procs, err := lister.Processes()
	if err != nil {
		out.OwnerWarnings = []string{"partial", "unobservable"}
		return out
	}
	totalRSS := int64(0)
	for _, p := range procs {
		if p.RSS > 0 {
			totalRSS += p.RSS
		}
	}
	if totalRSS == 0 {
		out.OwnerWarnings = []string{"unobservable"}
		return out
	}
	out.OwnersObserved = true
	out.Owners = attribute(procs, topN, ownerMap)
	if partial, ok := lister.(PartialLister); ok && partial.Partial() {
		out.OwnerWarnings = []string{"partial"}
	}
	return out
}

// attribute sums resident bytes by declared owner and folds everything else
// into other. It holds only slugs and other, never a process basename.
func attribute(procs []Process, topN int, ownerMap map[string]string) []OwnerUsage {
	byOwner := map[string]int64{}
	var other int64
	for _, p := range procs {
		slug := ownerMap[p.Base]
		if slug == "" || p.RSS <= 0 {
			if p.RSS > 0 {
				other += p.RSS
			}
			continue
		}
		byOwner[slug] += p.RSS
	}
	owners := make([]OwnerUsage, 0, len(byOwner))
	for slug, used := range byOwner {
		owners = append(owners, OwnerUsage{Owner: slug, Used: used})
	}
	sort.SliceStable(owners, func(i, j int) bool {
		if owners[i].Used != owners[j].Used {
			return owners[i].Used > owners[j].Used
		}
		return owners[i].Owner < owners[j].Owner
	})
	if len(owners) > topN {
		for _, extra := range owners[topN:] {
			other += extra.Used
		}
		owners = owners[:topN]
	}
	if other > 0 {
		owners = append(owners, OwnerUsage{Owner: "other", Used: other})
	}
	return owners
}

// pressureFromAvg10 maps a /proc/pressure/memory some avg10 percentage to the
// closed pressure vocabulary.
func pressureFromAvg10(v float64) string {
	switch {
	case v < 10:
		return "normal"
	case v < 50:
		return "warn"
	default:
		return "critical"
	}
}
