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
