// Package context implements Cubit's R6 context collector: stat-only
// measurement of declared directories and bounded reads of closed,
// harness-written counter JSON files.
//
// Nothing here is a Cubit root mode. Results become resources[] rows with
// resource_kind "context" and cubit_context_* metrics only. Directory
// measurement opens directories through contain.OpenRoot/Child, never follows
// a symlink, and never opens a regular file: every entry is lstat'd. Counter
// files are opened once (O_RDONLY|O_NOFOLLOW|O_NONBLOCK on unix), the opened
// descriptor must be a regular file, the read is capped at 64 KiB and the
// document must satisfy schemas/cubit.context-counters.v0.schema.json.
package context

import (
	"context"
	"io/fs"
	"os"
	"time"

	"github.com/Hedronite/cubit/internal/config"
	"github.com/Hedronite/cubit/internal/contain"
	"github.com/Hedronite/cubit/internal/walk"
)

// MaxCounterBytes is the cap on a counter JSON file read. Anything longer is
// refused as unobservable rather than parsed.
const MaxCounterBytes = 64 << 10

// DirSpec is one configured context.dirs[] entry, its path already expanded.
type DirSpec struct {
	Alias       string
	Path        string
	LimitBytes  int64
	MaxFiles    int64
	MaxDuration time.Duration
}

// DirUsage is one measured context directory. On error Used is zero, Observed
// is false and Warnings is ["unobservable"].
type DirUsage struct {
	Alias    string
	Used     int64
	Limit    int64
	Observed bool
	Warnings []string
}

// CounterSpec is one configured context.counters[] entry, its path already
// expanded. LimitTokens and StaleAfter are the effective configured values;
// LimitTokens of zero means use the counter file's limit_tokens, and
// StaleAfter of zero means no staleness check.
type CounterSpec struct {
	Alias       string
	Path        string
	LimitTokens int64
	StaleAfter  time.Duration
}

// CounterUsage is one read counter file. On error Used is zero, ActiveSessions
// is zero, Observed is false and Warnings is ["unobservable"].
type CounterUsage struct {
	Alias          string
	Used           int64 // used_tokens
	Limit          int64 // configured limit_tokens, else the file's
	ActiveSessions int64
	Observed       bool
	Warnings       []string
}

// Options carries the shared seams for one collection pass.
type Options struct {
	Refuse     *contain.Refuser // built from contain.NewRefuser, includes Builtin
	Now        func() time.Time // nil: time.Now
	Stat       walk.StatFunc    // nil: walk.StatOf
	DepthGuard int              // 0: config.DepthGuard (64)
}

// depthGuard returns the configured depth guard or config.DepthGuard.
func (o Options) depthGuard() int {
	if o.DepthGuard > 0 {
		return o.DepthGuard
	}
	return config.DepthGuard
}

func (o Options) now() func() time.Time {
	if o.Now != nil {
		return o.Now
	}
	return time.Now
}

// refuser returns the configured refuser or the built-in list alone.
func (o Options) refuser() *contain.Refuser {
	if o.Refuse != nil {
		return o.Refuse
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	r, err := contain.NewRefuser(home, nil, "")
	if err != nil {
		return &contain.Refuser{}
	}
	return r
}

func (o Options) stat(fi fs.FileInfo) (walk.Stat, bool) {
	if o.Stat != nil {
		return o.Stat(fi)
	}
	return walk.StatOf(fi)
}

// MeasureDirs measures every declared directory in order. It never returns
// nil; an empty list gives an empty slice. A cancelled ctx stops the current
// directory and every later one with a truncated warning.
func MeasureDirs(ctx context.Context, specs []DirSpec, opts Options) []DirUsage {
	if ctx == nil {
		ctx = context.Background()
	}
	out := make([]DirUsage, 0, len(specs))
	for _, spec := range specs {
		out = append(out, measureDir(ctx, spec, opts))
	}
	return out
}

// MeasureCounters reads every declared counter file in order. It never returns
// nil; an empty list gives an empty slice.
func MeasureCounters(specs []CounterSpec, opts Options) []CounterUsage {
	out := make([]CounterUsage, 0, len(specs))
	for _, spec := range specs {
		out = append(out, measureCounter(spec, opts))
	}
	return out
}
