// Package volume reads filesystem headroom for declared volumes. It is pure
// metadata: statfs only, never an open, read or write below the path, and the
// path itself never reaches a document or a metric. The probe function is
// injectable, so tests are hermetic.
package volume

import "sort"

// Probe is one configured volume, with its path already expanded.
type Probe struct {
	Alias string
	Path  string
}

// Statfs is the headroom one filesystem reports.
type Statfs struct {
	Total     int64 // limit
	Free      int64 // free bytes, including the reserve
	Available int64 // bytes available to an unprivileged writer
}

// StatfsFn reads one filesystem. StatfsUnix is the platform implementation.
type StatfsFn func(path string) (Statfs, error)

// Usage is one volume's result. On error the numbers are zero, Observed is
// false and Warnings is the closed enum value "unobservable".
type Usage struct {
	Alias     string
	Total     int64
	Used      int64
	Available int64
	Observed  bool
	Warnings  []string
}

// Measure reads every configured volume in alias order. It never returns nil;
// an empty probe list gives an empty slice.
func Measure(probes []Probe, fn StatfsFn) []Usage {
	if fn == nil {
		fn = StatfsUnix
	}
	out := make([]Usage, 0, len(probes))
	for _, p := range probes {
		st, err := fn(p.Path)
		if err != nil {
			out = append(out, Usage{Alias: p.Alias, Warnings: []string{"unobservable"}})
			continue
		}
		used := st.Total - st.Free
		if used < 0 {
			used = 0
		}
		if st.Total < 0 {
			st.Total = 0
		}
		if st.Available < 0 {
			st.Available = 0
		}
		out = append(out, Usage{
			Alias: p.Alias, Total: st.Total, Used: used, Available: st.Available,
			Observed: true, Warnings: []string{},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Alias < out[j].Alias })
	return out
}
