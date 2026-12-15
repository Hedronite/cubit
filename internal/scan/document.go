package scan

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"time"
)

// APIVersion is the value of the document's apiVersion field.
const APIVersion = "cubit.scan/v0"

// Document is cubit.scan/v0. Field order is the order the JSON is written in.
type Document struct {
	APIVersion  string     `json:"apiVersion"`
	GeneratedAt string     `json:"generated_at"`
	Observed    bool       `json:"observed"`    // at least one root was usable
	ValidFor    int        `json:"valid_for"`   // seconds the producer stands behind the document, >= 1
	Declaration *string    `json:"declaration"` // from the config; null when undeclared
	Host        string     `json:"host,omitempty"`
	Roots       []Root     `json:"roots"`
	Caps        DocCaps    `json:"caps"`
	Warnings    []Warning  `json:"warnings"`
	Resources   []Resource `json:"resources,omitempty"`

	// Memory is the host detail behind the memory resources: swap, compression
	// and pressure, which have no field in the resource contract. It is set for
	// an internal scan and is never part of the JSON.
	Memory *MemoryState `json:"-"`
}

// DocCaps are the process-wide caps.
type DocCaps struct {
	MaxWorkers int `json:"max_workers"`
	DepthGuard int `json:"depth_guard"`
}

// RootCaps are one root's own caps.
type RootCaps struct {
	MaxFiles           int64   `json:"max_files"`
	MaxDurationSeconds float64 `json:"max_duration_seconds"`
}

// Root is one scanned root.
type Root struct {
	Alias                    string      `json:"alias"`
	Mode                     string      `json:"mode"`
	Bytes                    int64       `json:"bytes"`
	Success                  bool        `json:"success"`
	Partial                  bool        `json:"partial"`
	Error                    string      `json:"error,omitempty"`
	LastSuccessAt            string      `json:"last_success_at,omitempty"`
	DurationSeconds          float64     `json:"duration_seconds"`
	Caps                     RootCaps    `json:"caps"`
	DiscoveryDepth           *int        `json:"discovery_depth,omitempty"`
	ProfilesEmitted          bool        `json:"profiles_emitted"`
	Workspaces               []Workspace `json:"workspaces"`
	WorkspacesFound          int         `json:"workspaces_found"`
	WorkspacesUnlabeled      int         `json:"workspaces_unlabeled"`
	WorkspacesUnlabeledBytes int64       `json:"workspaces_unlabeled_bytes"`
	Caches                   []Cache     `json:"caches"`
	Skipped                  []Skip      `json:"skipped"`

	// Errors is every error reason that applied, in the schema's order. The
	// document shows only the first (Error); the metrics counter increments for
	// all of them. It is not part of the JSON.
	Errors []string `json:"-"`
}

// Workspace is one labelled workspace.
type Workspace struct {
	Name     string    `json:"name"`
	Bytes    int64     `json:"bytes"`
	Profiles *Profiles `json:"profiles,omitempty"`
}

// Profiles is the per-profile split. All five keys always appear.
type Profiles struct {
	Debug       int64 `json:"debug"`
	Release     int64 `json:"release"`
	Doc         int64 `json:"doc"`
	Incremental int64 `json:"incremental"`
	Other       int64 `json:"other"`
}

// Cache is one fixed cache area.
type Cache struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

// Skip is a count of entries or subtrees skipped for one reason.
type Skip struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Warning names a root, a closed reason and a count. Never a path.
type Warning struct {
	Root   string `json:"root"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Resource is one host resource row: a configured volume, host memory, or a
// context directory/counter. It is emitted only when volumes, memory or context
// are configured, so a legacy document has no resources key at all.
type Resource struct {
	ResourceKind string   `json:"resource_kind"`
	Subject      string   `json:"subject"`
	Owner        string   `json:"owner"`
	Used         int64    `json:"used"`
	Limit        int64    `json:"limit"`
	Reclaimable  int64    `json:"reclaimable"`
	Observed     bool     `json:"observed"`
	Warnings     []string `json:"warnings"`

	// Available is for the volume gauges; the resource contract has no such
	// member, so it is never written.
	Available int64 `json:"-"`

	// ContextKind ("dir" or "counter") and ActiveSessions are for the context
	// gauges. The resource contract has no such members, so they are never
	// written; a counter row's Used and Limit carry token counts.
	ContextKind    string `json:"-"`
	ActiveSessions int64  `json:"-"`
}

// MemoryState is the host memory detail a collector needs for its gauges. It
// is internal: the document carries the same facts as memory resources.
type MemoryState struct {
	Total           int64
	Used            int64
	Available       int64
	SwapTotal       int64
	SwapUsed        int64
	Compressed      int64
	CompressedKnown bool
	Pressure        string
	Observed        bool
	Owners          []MemoryOwner
}

// MemoryOwner is one attributed owner row.
type MemoryOwner struct {
	Owner string
	Used  int64
}

// JSON renders the document: two-space indent, trailing newline. Output is
// sorted and deterministic.
func (d *Document) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Decode reads a document strictly: an unknown field is an error.
func Decode(r io.Reader) (*Document, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var d Document
	if err := dec.Decode(&d); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, io.ErrUnexpectedEOF
	}
	return &d, nil
}

// Normalize re-renders a document through JSON, which is the round trip the
// fuzz target pins as byte-stable.
func Normalize(b []byte) ([]byte, error) {
	d, err := Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return d.JSON()
}

// ExitCode is the public contract of docs/cli.md: 0 every root is usable and
// complete, 2 no root is usable, 1 anything between.
func (d *Document) ExitCode() int {
	usable, clean := false, true
	for i := range d.Roots {
		r := &d.Roots[i]
		if r.Success {
			usable = true
		}
		if !r.Success || r.Partial {
			clean = false
		}
	}
	switch {
	case clean && usable:
		return 0
	case !usable:
		return 2
	default:
		return 1
	}
}

func round3(s float64) float64 { return math.Round(s*1000) / 1000 }

func rfc3339(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
