// Package plan derives a read-only reclaim plan from a scan document. It is
// pure and deterministic: the same document always gives the same bytes, and
// nothing is opened, written, deleted or executed. It emits only closed-enum
// hints and labels, never a command or a path.
package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Hedronite/cubit/internal/config"
	"github.com/Hedronite/cubit/internal/scan"
)

// APIVersion is the plan document version.
const APIVersion = "cubit.plan/v0"

// ErrOverflow means the plan's reclaimable sum does not fit int64. The planner
// fails closed rather than publish a total that is not the exact item sum.
var ErrOverflow = errors.New("reclaimable total overflows int64")

// Safety is the plan's advice class.
type Safety string

// The two safety words.
const (
	Safe   Safety = "safe"
	Review Safety = "review"
)

// Hints is the closed enum of actions a plan may name. It never holds a shell
// command, a path or a destructive flag.
type Hints string

// The closed hint values.
const (
	HintCache       Hints = "cache_reclaimable"
	HintTarget      Hints = "target_reclaimable"
	HintIncremental Hints = "incremental_reclaimable"
	HintWorkspace   Hints = "workspace_review"
)

// The closed warning values.
const (
	WarnNoCandidates   = "no_candidates"
	WarnUnobservedRoot = "unobserved_root"
	WarnPartialScan    = "partial_scan"
)

var (
	aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	labelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(/[a-z0-9._-]+)*$`)
	targetItem   = "target"
)

// Plan is cubit.plan/v0, in schema key order.
type Plan struct {
	APIVersion            string   `json:"apiVersion"`
	GeneratedAt           string   `json:"generated_at"`
	Host                  string   `json:"host,omitempty"`
	TotalReclaimableBytes int64    `json:"total_reclaimable_bytes"`
	Items                 []Item   `json:"items"`
	Warnings              []string `json:"warnings"`
}

// Item is one reclaim candidate.
type Item struct {
	Kind             string `json:"kind"`
	Subject          string `json:"subject"`
	Item             string `json:"item"`
	ReclaimableBytes int64  `json:"reclaimable_bytes"`
	Safety           Safety `json:"safety"`
	Hint             Hints  `json:"hint"`
}

// Build derives a plan from a scan document. A cache area is safe to reclaim;
// a workspace target or its incremental profile is review. Zero-byte
// candidates are left out, and the total is the exact sum of the items. A sum
// that would overflow int64 is an error, never a saturated total.
func Build(doc scan.Document) (Plan, error) {
	p := Plan{
		APIVersion:  APIVersion,
		GeneratedAt: timestamp(doc.GeneratedAt),
		Items:       []Item{},
		Warnings:    []string{},
	}
	if aliasPattern.MatchString(doc.Host) {
		p.Host = doc.Host
	}
	partial := false
	for i := range doc.Roots {
		r := &doc.Roots[i]
		if !r.Success || r.Partial {
			partial = true
		}
		if !cacheMode(r.Mode) {
			for _, ws := range r.Workspaces {
				if !validLabel(ws.Name) {
					continue
				}
				if ws.Profiles != nil {
					inc := ws.Profiles.Incremental
					if base := ws.Bytes - inc; base > 0 {
						p.add(Item{Kind: "workspace", Subject: ws.Name, Item: targetItem,
							ReclaimableBytes: base, Safety: Review, Hint: HintTarget})
					}
					if inc > 0 {
						p.add(Item{Kind: "profile", Subject: ws.Name, Item: "incremental",
							ReclaimableBytes: inc, Safety: Review, Hint: HintIncremental})
					}
					continue
				}
				if ws.Bytes > 0 {
					p.add(Item{Kind: "workspace", Subject: ws.Name, Item: targetItem,
						ReclaimableBytes: ws.Bytes, Safety: Review, Hint: HintTarget})
				}
			}
			continue
		}
		if !aliasPattern.MatchString(r.Alias) {
			continue
		}
		for _, c := range r.Caches {
			if c.Bytes <= 0 || !knownCacheKind(c.Kind) {
				continue
			}
			p.add(Item{Kind: "cache", Subject: r.Alias, Item: c.Kind,
				ReclaimableBytes: c.Bytes, Safety: Safe, Hint: HintCache})
		}
	}
	if len(p.Items) == 0 {
		p.Warnings = append(p.Warnings, WarnNoCandidates)
	}
	if !doc.Observed {
		p.Warnings = append(p.Warnings, WarnUnobservedRoot)
	}
	if partial {
		p.Warnings = append(p.Warnings, WarnPartialScan)
	}
	sort.Strings(p.Warnings)
	sort.SliceStable(p.Items, func(i, j int) bool {
		a, b := p.Items[i], p.Items[j]
		if a.ReclaimableBytes != b.ReclaimableBytes {
			return a.ReclaimableBytes > b.ReclaimableBytes
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Subject != b.Subject {
			return a.Subject < b.Subject
		}
		return a.Item < b.Item
	})
	for _, item := range p.Items {
		if item.ReclaimableBytes > math.MaxInt64-p.TotalReclaimableBytes {
			return Plan{}, ErrOverflow
		}
		p.TotalReclaimableBytes += item.ReclaimableBytes
	}
	return p, nil
}

func (p *Plan) add(item Item) { p.Items = append(p.Items, item) }

// JSON renders the plan: two-space indent, trailing newline, deterministic.
func (p Plan) JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode reads a plan strictly: an unknown field is an error.
func Decode(r io.Reader) (Plan, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var p Plan
	if err := dec.Decode(&p); err != nil {
		return Plan{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Plan{}, errors.New("trailing data after the plan")
	}
	return p, nil
}

// validLabel is the plan schema's label: lowercase, at most 64 bytes, and no
// dot segment.
func validLabel(s string) bool {
	if len(s) > 64 || !labelPattern.MatchString(s) {
		return false
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func cacheMode(mode string) bool {
	switch mode {
	case config.CargoHome, config.Sccache, config.GoModCache, config.BunCache, config.NpmCache:
		return true
	}
	return false
}

func knownCacheKind(kind string) bool {
	switch kind {
	case "registry-cache", "registry-src", "registry-index", "git-db", "git-checkouts",
		"cargo-bin", "sccache", "go-mod-cache", "bun-cache", "npm-cache":
		return true
	}
	return false
}

// timestamp keeps an RFC 3339 UTC instant, or falls back to the epoch for a
// document that does not carry one. The fallback keeps every plan valid.
func timestamp(s string) string {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return "1970-01-01T00:00:00Z"
}
