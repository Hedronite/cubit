package scan

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	ctxcollect "github.com/Hedronite/cubit/internal/context"
)

func TestContextResourcesComeOnlyFromContextBlock(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.bin"), bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(base, "counter.json")
	body := `{"apiVersion":"cubit.context-counters/v0","used_tokens":45000,"limit_tokens":100000,"active_sessions":3,"updated_at":"2026-01-15T11:55:00Z"}`
	if err := os.WriteFile(counter, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := ctxcollectRefuser()
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Host: "lab", Refuse: ref,
		Context: &ContextSpec{
			Dirs:     []ctxcollect.DirSpec{{Alias: "notes", Path: dir, LimitBytes: 500000000, MaxFiles: 100000, MaxDuration: time.Minute}},
			Counters: []ctxcollect.CounterSpec{{Alias: "harness", Path: counter, LimitTokens: 75000, StaleAfter: 10 * time.Minute}},
		},
	}
	doc, err := Scan(context.Background(), spec, Env{Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Resources) != 2 {
		t.Fatalf("resources = %+v", doc.Resources)
	}
	// Sorted by resource_kind, subject, owner: harness before notes.
	first, second := doc.Resources[0], doc.Resources[1]
	if first.ResourceKind != "context" || first.Subject != "harness" || first.Owner != "harness" ||
		!first.Observed || first.Used != 45000 || first.Limit != 75000 || first.ActiveSessions != 3 || first.ContextKind != "counter" {
		t.Errorf("counter row = %+v", first)
	}
	if second.ResourceKind != "context" || second.Subject != "notes" || second.Owner != "notes" ||
		!second.Observed || second.Used <= 0 || second.Limit != 500000000 || second.ContextKind != "dir" {
		t.Errorf("dir row = %+v", second)
	}
	out, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(`"mode": "context"`)) {
		t.Fatal("context appeared as a root mode")
	}
	for _, want := range []string{`"resource_kind": "context"`, `"subject": "harness"`, `"warnings": []`} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("JSON lacks %s:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{`"ContextKind"`, `"ActiveSessions"`, `"Available"`} {
		if bytes.Contains(out, []byte(forbidden)) {
			t.Errorf("JSON leaked internal field %s:\n%s", forbidden, out)
		}
	}
}

func TestContextScanStaleAndLegacyOmitted(t *testing.T) {
	base := t.TempDir()
	counter := filepath.Join(base, "counter.json")
	body := `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":1,"updated_at":"2026-01-15T11:00:00Z"}`
	if err := os.WriteFile(counter, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := ctxcollectRefuser()
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Host: "lab", Refuse: ref, Context: &ContextSpec{Counters: []ctxcollect.CounterSpec{
		{Alias: "harness", Path: counter, StaleAfter: 10 * time.Minute},
	}}}
	doc, err := Scan(context.Background(), spec, Env{Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Resources) != 1 || doc.Resources[0].Observed || len(doc.Resources[0].Warnings) != 1 || doc.Resources[0].Warnings[0] != "unobservable" {
		t.Fatalf("stale row = %+v", doc.Resources)
	}
	// Without context, volumes or memory, resources stays absent.
	legacySpec := Spec{Host: "lab", Refuse: ref}
	legacy, err := Scan(context.Background(), legacySpec, Env{Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Resources != nil {
		t.Fatalf("legacy resources = %+v", legacy.Resources)
	}
	out, err := legacy.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(`"resources"`)) {
		t.Fatalf("legacy JSON carries resources:\n%s", out)
	}
}

func TestContextScanWiresDepthGuardAndCancel(t *testing.T) {
	base := t.TempDir()
	deep := filepath.Join(base, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "deep.bin"), bytes.Repeat([]byte("x"), 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := ctxcollectRefuser()
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Host: "lab", Refuse: ref, DepthGuard: 2,
		Context: &ContextSpec{Dirs: []ctxcollect.DirSpec{{Alias: "notes", Path: base, MaxFiles: 100000, MaxDuration: time.Minute}}},
	}
	doc, err := Scan(context.Background(), spec, Env{Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Resources) != 1 || !doc.Resources[0].Observed || doc.Resources[0].Used >= 1<<20 ||
		len(doc.Resources[0].Warnings) != 1 || doc.Resources[0].Warnings[0] != "partial" {
		t.Fatalf("depth guard did not reach the context collector: %+v", doc.Resources)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled, err := Scan(ctx, spec, Env{Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.Resources) != 1 || !cancelled.Resources[0].Observed || cancelled.Resources[0].Used != 0 ||
		len(cancelled.Resources[0].Warnings) != 1 || cancelled.Resources[0].Warnings[0] != "truncated" {
		t.Fatalf("cancellation did not reach the context collector: %+v", cancelled.Resources)
	}
}
