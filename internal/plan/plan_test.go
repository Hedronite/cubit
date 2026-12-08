package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/schemas"
)

func planSchema(t testing.TB) *jsonschema.Schema {
	t.Helper()
	var meta struct {
		ID string `json:"$id"`
	}
	if err := json.Unmarshal(schemas.Plan, &meta); err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemas.Plan))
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

func validate(t testing.TB, p Plan) {
	t.Helper()
	b, err := p.JSON()
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if err := planSchema(t).Validate(inst); err != nil {
		t.Fatalf("plan does not validate: %v\n%s", err, b)
	}
}

func mustBuild(t testing.TB, doc scan.Document) Plan {
	t.Helper()
	p, err := Build(doc)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func sampleDoc() scan.Document {
	inc := scan.Profiles{Incremental: 30}
	return scan.Document{
		APIVersion: scan.APIVersion, GeneratedAt: "2026-01-15T12:00:00Z", Observed: true, Host: "lab",
		Roots: []scan.Root{
			{Alias: "cache", Mode: "sccache", Success: true, Caches: []scan.Cache{{Kind: "sccache", Bytes: 100}}},
			{Alias: "checkout", Mode: "workspace-root", Success: true, Workspaces: []scan.Workspace{
				{Name: "app-cli", Bytes: 100, Profiles: &inc},
				{Name: "libs/core", Bytes: 50},
				{Name: "empty", Bytes: 0},
			}},
		},
	}
}

func TestBuild(t *testing.T) {
	p := mustBuild(t, sampleDoc())
	validate(t, p)
	if p.TotalReclaimableBytes != 250 || len(p.Items) != 4 {
		t.Fatalf("plan = %+v", p)
	}
	want := []struct {
		kind, subject, item string
		bytes               int64
		safety              Safety
	}{
		{"cache", "cache", "sccache", 100, Safe},
		{"workspace", "app-cli", "target", 70, Review},
		{"workspace", "libs/core", "target", 50, Review},
		{"profile", "app-cli", "incremental", 30, Review},
	}
	for i, w := range want {
		got := p.Items[i]
		if got.Kind != w.kind || got.Subject != w.subject || got.Item != w.item ||
			got.ReclaimableBytes != w.bytes || got.Safety != w.safety {
			t.Errorf("%d: %+v, want %+v", i, got, w)
		}
	}
}

func TestWarningsAndZeroCandidates(t *testing.T) {
	p := mustBuild(t, scan.Document{GeneratedAt: "not a time"})
	validate(t, p)
	if p.TotalReclaimableBytes != 0 || len(p.Items) != 0 || p.GeneratedAt != "1970-01-01T00:00:00Z" {
		t.Fatalf("%+v", p)
	}
	if len(p.Warnings) != 2 || p.Warnings[0] != WarnNoCandidates || p.Warnings[1] != WarnUnobservedRoot {
		t.Fatalf("warnings = %v", p.Warnings)
	}
	d := sampleDoc()
	d.Roots[0].Partial = true
	p = mustBuild(t, d)
	if p.Warnings[len(p.Warnings)-1] != WarnPartialScan {
		t.Fatalf("warnings = %v", p.Warnings)
	}
}

func TestNoPathOrCommandEverAppears(t *testing.T) {
	d := sampleDoc()
	d.Roots[1].Workspaces = append(d.Roots[1].Workspaces,
		scan.Workspace{Name: "/abs/path", Bytes: 5},
		scan.Workspace{Name: "../escape", Bytes: 6},
		scan.Workspace{Name: "a/../b", Bytes: 7},
		scan.Workspace{Name: strings.Repeat("a", 65), Bytes: 8},
	)
	p := mustBuild(t, d)
	b, err := p.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"/abs/path", "../escape", "a/../b", "rm ", "shell", "/bin/"} {
		if bytes.Contains(b, []byte(banned)) {
			t.Errorf("plan carries %q:\n%s", banned, b)
		}
	}
}

func FuzzPlanJSON(f *testing.F) {
	example, err := os.ReadFile(filepath.Join("..", "..", "examples", "scan.json"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(example)
	f.Add([]byte(`{"apiVersion":"cubit.scan/v0","generated_at":"2026-01-15T12:00:00Z","roots":[],"caps":{"max_workers":1,"depth_guard":64},"warnings":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"roots":[{"alias":"a","mode":"sccache","success":true,"caches":[{"kind":"sccache","bytes":9223372036854775807}]}]}`))
	f.Fuzz(func(t *testing.T, in []byte) {
		doc, err := scan.Decode(bytes.NewReader(in))
		if err != nil {
			return
		}
		p, err := Build(*doc)
		if err != nil {
			if !errors.Is(err, ErrOverflow) {
				t.Fatalf("unexpected error: %v", err)
			}
			return
		}
		validate(t, p)
		var sum int64
		for _, item := range p.Items {
			if item.ReclaimableBytes > math.MaxInt64-sum {
				t.Fatalf("emitted plan overflows: item %+v, total %d", item, p.TotalReclaimableBytes)
			}
			sum += item.ReclaimableBytes
		}
		if sum != p.TotalReclaimableBytes {
			t.Fatalf("total %d is not the exact sum %d", p.TotalReclaimableBytes, sum)
		}
		once, err := p.JSON()
		if err != nil {
			t.Fatal(err)
		}
		back, err := Decode(bytes.NewReader(once))
		if err != nil {
			t.Fatalf("plan does not decode: %v\n%s", err, once)
		}
		twice, err := back.JSON()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(once, twice) {
			t.Fatalf("round trip is not byte-stable:\n%s\n%s", once, twice)
		}
	})
}

// TestExamplePlanIsTheExampleScan: examples/plan.json is exactly Build of
// examples/scan.json, and it is a valid cubit.plan/v0.
func TestExamplePlanIsTheExampleScan(t *testing.T) {
	scanBody, err := os.ReadFile(filepath.Join("..", "..", "examples", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := scan.Decode(bytes.NewReader(scanBody))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Build(*doc)
	if err != nil {
		t.Fatal(err)
	}
	want, err := p.JSON()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "examples", "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("examples/plan.json differs from Build(scan):\n--- want\n%s--- got\n%s", want, got)
	}
	decoded, err := Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	validate(t, decoded)
}

func TestBuildRefusesOverflow(t *testing.T) {
	max := int64(math.MaxInt64)
	doc := scan.Document{
		GeneratedAt: "2026-01-15T12:00:00Z", Observed: true,
		Roots: []scan.Root{
			{Alias: "a", Mode: "sccache", Success: true, Caches: []scan.Cache{{Kind: "sccache", Bytes: max}}},
			{Alias: "b", Mode: "sccache", Success: true, Caches: []scan.Cache{{Kind: "sccache", Bytes: max}}},
		},
	}
	if _, err := Build(doc); !errors.Is(err, ErrOverflow) {
		t.Fatalf("err = %v, want %v", err, ErrOverflow)
	}
}
