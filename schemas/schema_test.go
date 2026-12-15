package schemas_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/cubit/schemas"
)

// compile turns one embedded schema into a validator, through its own $id.
func compile(t *testing.T, raw []byte) *jsonschema.Schema {
	t.Helper()
	var meta struct {
		ID string `json:"$id"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.ID == "" {
		t.Fatalf("schema has no $id (%v)", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(meta.ID, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func instance(t *testing.T, doc any) any {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPlanSchema: the plan document accepts a closed-enum item and refuses a
// raw path, a shell-looking hint and an unknown key.
func TestPlanSchema(t *testing.T) {
	s := compile(t, schemas.Plan)
	base := func() map[string]any {
		return map[string]any{
			"apiVersion":              "cubit.plan/v0",
			"generated_at":            "2026-01-15T12:00:00Z",
			"host":                    "lab",
			"total_reclaimable_bytes": 10,
			"items": []any{map[string]any{
				"kind": "cache", "subject": "checkout", "item": "sccache",
				"reclaimable_bytes": 10, "safety": "safe", "hint": "cache_reclaimable",
			}},
			"warnings": []any{},
		}
	}
	if err := s.Validate(instance(t, base())); err != nil {
		t.Fatalf("a minimal plan is refused: %v", err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"raw path subject": func(d map[string]any) {
			d["items"].([]any)[0].(map[string]any)["subject"] = "/Volumes/Image"
		},
		"shell hint": func(d map[string]any) {
			d["items"].([]any)[0].(map[string]any)["hint"] = "rm -rf"
		},
		"unknown item key": func(d map[string]any) {
			d["items"].([]any)[0].(map[string]any)["path"] = "/tmp/x"
		},
		"negative bytes": func(d map[string]any) { d["total_reclaimable_bytes"] = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			doc := base()
			mutate(doc)
			if err := s.Validate(instance(t, doc)); err == nil {
				t.Fatal("schema accepted a document it must reject")
			}
		})
	}
}

// TestScanResources: resources[] is optional, and an item is the closed shape
// with no free text and no path.
func TestScanResources(t *testing.T) {
	s := compile(t, schemas.Scan)
	doc := func() map[string]any {
		return map[string]any{
			"apiVersion":   "cubit.scan/v0",
			"generated_at": "2026-01-15T12:00:00Z",
			"roots":        []any{},
			"caps":         map[string]any{"max_workers": 1, "depth_guard": 64},
			"warnings":     []any{},
		}
	}
	if err := s.Validate(instance(t, doc())); err != nil {
		t.Fatalf("a document without resources is refused: %v", err)
	}
	with := doc()
	with["resources"] = []any{map[string]any{
		"resource_kind": "volume", "subject": "scratch", "owner": "scratch",
		"used": 10, "limit": 20, "reclaimable": 0, "observed": true, "warnings": []any{"partial"},
	}}
	if err := s.Validate(instance(t, with)); err != nil {
		t.Fatalf("a resources row is refused: %v", err)
	}
	bad := doc()
	bad["resources"] = []any{map[string]any{
		"resource_kind": "volume", "subject": "scratch", "owner": "scratch",
		"used": 10, "limit": 20, "reclaimable": 0, "observed": true, "warnings": []any{"no space on /dev/disk3s5"},
	}}
	if err := s.Validate(instance(t, bad)); err == nil {
		t.Fatal("free-text warning accepted")
	}
}

// TestConfigContextBlock: the optional context block validates and refuses a
// context root mode, oversized lists, bad slugs/paths and unknown keys.
func TestConfigContextBlock(t *testing.T) {
	s := compile(t, schemas.Config)
	doc := func() map[string]any {
		return map[string]any{
			"apiVersion": "cubit.config/v0",
			"roots":      []any{map[string]any{"alias": "r", "path": "/srv/r", "mode": "sccache"}},
			"context": map[string]any{
				"dirs": []any{map[string]any{
					"alias": "notes", "path": "/srv/notes", "limit_bytes": 100,
					"max_files": 2000, "max_duration": "30s",
				}},
				"counters": []any{map[string]any{
					"alias": "harness", "path": "/srv/counter.json",
					"limit_tokens": 1000, "stale_after": "10m",
				}},
			},
		}
	}
	if err := s.Validate(instance(t, doc())); err != nil {
		t.Fatalf("a context config is refused: %v", err)
	}
	// A context block may declare only one of the two lists.
	onlyDirs := doc()
	delete(onlyDirs["context"].(map[string]any), "counters")
	if err := s.Validate(instance(t, onlyDirs)); err != nil {
		t.Fatalf("context with only dirs is refused: %v", err)
	}
	if err := s.Validate(instance(t, map[string]any{
		"apiVersion": "cubit.config/v0",
		"roots":      []any{map[string]any{"alias": "r", "path": "/srv/r", "mode": "sccache"}},
		"context":    map[string]any{},
	})); err != nil {
		t.Fatalf("empty context block is refused: %v", err)
	}
	cases := map[string]func(map[string]any){
		"context is a root mode": func(d map[string]any) {
			d["roots"] = []any{map[string]any{"alias": "r", "path": "/srv/r", "mode": "context"}}
		},
		"unknown context key": func(d map[string]any) {
			d["context"].(map[string]any)["labels"] = []any{}
		},
		"unknown dir key": func(d map[string]any) {
			d["context"].(map[string]any)["dirs"].([]any)[0].(map[string]any)["label"] = "x"
		},
		"unknown counter key": func(d map[string]any) {
			d["context"].(map[string]any)["counters"].([]any)[0].(map[string]any)["seat"] = "x"
		},
		"bad slug": func(d map[string]any) {
			d["context"].(map[string]any)["dirs"].([]any)[0].(map[string]any)["alias"] = "Notes!"
		},
		"relative path": func(d map[string]any) {
			d["context"].(map[string]any)["counters"].([]any)[0].(map[string]any)["path"] = "relative.json"
		},
		"too many dirs": func(d map[string]any) {
			items := make([]any, 33)
			for i := range items {
				items[i] = map[string]any{"alias": "d", "path": "/srv/n"}
			}
			d["context"].(map[string]any)["dirs"] = items
		},
		"too many counters": func(d map[string]any) {
			items := make([]any, 33)
			for i := range items {
				items[i] = map[string]any{"alias": "c", "path": "/srv/c.json"}
			}
			d["context"].(map[string]any)["counters"] = items
		},
		"empty dirs": func(d map[string]any) {
			d["context"].(map[string]any)["dirs"] = []any{}
		},
		"max_files below floor": func(d map[string]any) {
			d["context"].(map[string]any)["dirs"].([]any)[0].(map[string]any)["max_files"] = 10
		},
		"limit bytes zero": func(d map[string]any) {
			d["context"].(map[string]any)["dirs"].([]any)[0].(map[string]any)["limit_bytes"] = 0
		},
		"bad duration": func(d map[string]any) {
			d["context"].(map[string]any)["counters"].([]any)[0].(map[string]any)["stale_after"] = "10 minutes"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := doc()
			mutate(d)
			if err := s.Validate(instance(t, d)); err == nil {
				t.Fatal("schema accepted a document it must reject")
			}
		})
	}
}

// TestScanContextResource: a context row is a closed resource row, never a
// root mode, and its warnings are the closed resource warnings.
func TestScanContextResource(t *testing.T) {
	s := compile(t, schemas.Scan)
	doc := map[string]any{
		"apiVersion": "cubit.scan/v0", "generated_at": "2026-01-15T12:00:00Z",
		"roots": []any{}, "caps": map[string]any{"max_workers": 1, "depth_guard": 64}, "warnings": []any{},
		"resources": []any{map[string]any{
			"resource_kind": "context", "subject": "notes", "owner": "notes",
			"used": 10, "limit": 20, "reclaimable": 0, "observed": true,
			"warnings": []any{"partial", "truncated"},
		}},
	}
	if err := s.Validate(instance(t, doc)); err != nil {
		t.Fatalf("context resource row refused: %v", err)
	}
	bad := map[string]any{
		"apiVersion": "cubit.scan/v0", "generated_at": "2026-01-15T12:00:00Z",
		"roots": []any{}, "caps": map[string]any{"max_workers": 1, "depth_guard": 64}, "warnings": []any{},
		"resources": []any{map[string]any{
			"resource_kind": "context", "subject": "notes", "owner": "notes",
			"used": 10, "limit": 20, "reclaimable": 0, "observed": true,
			"warnings": []any{"seat-name"},
		}},
	}
	if err := s.Validate(instance(t, bad)); err == nil {
		t.Fatal("free-text context warning accepted")
	}
}

// TestContextCountersSchema: the embedded counter schema is closed, integer
// only, and accepts only a UTC timestamp as text.
func TestContextCountersSchema(t *testing.T) {
	s := compile(t, schemas.Counters)
	base := func() map[string]any {
		return map[string]any{
			"apiVersion":  "cubit.context-counters/v0",
			"used_tokens": 1, "limit_tokens": 2, "active_sessions": 0,
		}
	}
	if err := s.Validate(instance(t, base())); err != nil {
		t.Fatalf("minimal counter refused: %v", err)
	}
	withUpdated := base()
	withUpdated["updated_at"] = "2026-01-15T12:00:00Z"
	if err := s.Validate(instance(t, withUpdated)); err != nil {
		t.Fatalf("counter with updated_at refused: %v", err)
	}
	cases := map[string]func(map[string]any){
		"wrong apiVersion": func(d map[string]any) { d["apiVersion"] = "cubit.context-counters/v1" },
		"missing used":     func(d map[string]any) { delete(d, "used_tokens") },
		"missing limit":    func(d map[string]any) { delete(d, "limit_tokens") },
		"missing sessions": func(d map[string]any) { delete(d, "active_sessions") },
		"extra seat":       func(d map[string]any) { d["seat"] = "operator" },
		"extra path":       func(d map[string]any) { d["path"] = "/srv/counter.json" },
		"negative used":    func(d map[string]any) { d["used_tokens"] = -1 },
		"fractional used":  func(d map[string]any) { d["used_tokens"] = 1.5 },
		"string count":     func(d map[string]any) { d["limit_tokens"] = "2" },
		"offset timestamp": func(d map[string]any) { d["updated_at"] = "2026-01-15T12:00:00+02:00" },
		"free text update": func(d map[string]any) { d["updated_at"] = "now" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := base()
			mutate(d)
			if err := s.Validate(instance(t, d)); err == nil {
				t.Fatal("schema accepted a counter document it must reject")
			}
		})
	}
}

// TestConfigVolumesAndMemory: the new optional blocks validate, and a key
// outside the owner-map grammar is refused.
func TestConfigVolumesAndMemory(t *testing.T) {
	s := compile(t, schemas.Config)
	doc := func() map[string]any {
		return map[string]any{
			"apiVersion": "cubit.config/v0",
			"roots":      []any{map[string]any{"alias": "r", "path": "/srv/r", "mode": "go-mod-cache"}},
			"volumes":    []any{map[string]any{"alias": "scratch", "path": "/srv/scratch"}},
			"memory": map[string]any{
				"enabled": true, "top_owners": 4, "owner_map": map[string]any{"cargo": "builder"},
			},
		}
	}
	if err := s.Validate(instance(t, doc())); err != nil {
		t.Fatalf("a config with volumes and memory is refused: %v", err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"owner key with slash": func(d map[string]any) {
			d["memory"].(map[string]any)["owner_map"] = map[string]any{"cargo/bin": "builder"}
		},
		"top owners over cap": func(d map[string]any) { d["memory"].(map[string]any)["top_owners"] = 17 },
		"volume path relative": func(d map[string]any) {
			d["volumes"].([]any)[0].(map[string]any)["path"] = "relative"
		},
		"unknown volume key": func(d map[string]any) {
			d["volumes"].([]any)[0].(map[string]any)["label"] = "x"
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := doc()
			mutate(d)
			if err := s.Validate(instance(t, d)); err == nil {
				t.Fatal("schema accepted a document it must reject")
			}
		})
	}
}
