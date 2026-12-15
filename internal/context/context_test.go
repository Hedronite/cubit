package context

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/cubit/internal/config"
	"github.com/Hedronite/cubit/internal/contain"
	"github.com/Hedronite/cubit/internal/walk"
)

var fixed = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func refuser(t *testing.T, home string) *contain.Refuser {
	t.Helper()
	r, err := contain.NewRefuser(home, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func opts(t *testing.T) Options {
	return Options{Refuse: refuser(t, "/nonexistent-home"), Now: func() time.Time { return fixed }}
}

func writeDirFile(t *testing.T, dir, name string, n int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func measureOneCtx(t *testing.T, ctx context.Context, spec DirSpec, o Options) DirUsage {
	t.Helper()
	out := MeasureDirs(ctx, []DirSpec{spec}, o)
	if len(out) != 1 {
		t.Fatalf("got %d rows", len(out))
	}
	return out[0]
}

func measureOne(t *testing.T, spec DirSpec, o Options) DirUsage {
	t.Helper()
	return measureOneCtx(t, context.Background(), spec, o)
}

// A regular file with mode 0000 is measured cleanly: the collector only
// lstat's it and never opens it.
func TestContextDirIsStatOnly(t *testing.T) {
	dir := t.TempDir()
	file := writeDirFile(t, dir, "secret.dat", 4096)
	if err := os.Chmod(file, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(file, 0o644) })
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, LimitBytes: 999, MaxFiles: 100000, MaxDuration: time.Minute}, opts(t))
	if !u.Observed || u.Used <= 0 || u.Limit != 999 {
		t.Fatalf("reading a mode-0000 file failed: %+v", u)
	}
	if len(u.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %+v", u)
	}
}

// A symlink is counted as its own link entry and never followed, so the large
// file outside the context directory does not appear in the total.
func TestContextDirNeverFollowsSymlinks(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	writeDirFile(t, outside, "huge.bin", 1<<20)
	dir := filepath.Join(base, "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "huge.bin"), filepath.Join(dir, "linked-file")); err != nil {
		t.Fatal(err)
	}
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: time.Minute}, opts(t))
	if !u.Observed || u.Used >= 1<<20 {
		t.Fatalf("symlink target was followed: %+v", u)
	}
}

// A refused subtree is skipped and marks the row partial; its bytes do not
// count.
func TestContextDirSkipsRefusedSubtree(t *testing.T) {
	dir := t.TempDir()
	writeDirFile(t, filepath.Join(dir, ".ssh"), "key", 1<<20)
	writeDirFile(t, dir, "plain.bin", 4096)
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: time.Minute}, opts(t))
	if !u.Observed || u.Used >= 1<<20 {
		t.Fatalf("refused subtree was measured: %+v", u)
	}
	if len(u.Warnings) != 1 || u.Warnings[0] != "partial" {
		t.Fatalf("warnings = %v, want [partial]", u.Warnings)
	}
}

func TestContextDirMaxFilesTruncates(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeDirFile(t, dir, name, 16)
	}
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 2, MaxDuration: time.Minute}, opts(t))
	if !u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "truncated" {
		t.Fatalf("got %+v, want observed with truncated", u)
	}
}

func TestContextDirDepthGuard(t *testing.T) {
	dir := t.TempDir()
	writeDirFile(t, filepath.Join(dir, "a"), "shallow.bin", 4096)
	writeDirFile(t, filepath.Join(dir, "a", "b", "c"), "deep.bin", 1<<20)
	o := opts(t)
	o.DepthGuard = 2
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: time.Minute}, o)
	if !u.Observed || u.Used >= 1<<20 {
		t.Fatalf("a directory below the depth guard was measured: %+v", u)
	}
	if len(u.Warnings) != 1 || u.Warnings[0] != "partial" {
		t.Fatalf("warnings = %v, want [partial]", u.Warnings)
	}
}

func TestContextDepthGuardDefaultsToConfig(t *testing.T) {
	if got := (Options{}).depthGuard(); got != config.DepthGuard {
		t.Fatalf("default depth guard = %d, want config.DepthGuard (%d)", got, config.DepthGuard)
	}
}

func TestContextDirCancelIsTruncated(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		writeDirFile(t, dir, fmt.Sprintf("f%02d", i), 4096)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	o := opts(t)
	o.Stat = func(fi fs.FileInfo) (walk.Stat, bool) {
		calls++
		if calls == 2 {
			cancel()
		}
		return walk.StatOf(fi)
	}
	u := measureOneCtx(t, ctx, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: time.Minute}, o)
	if !u.Observed || u.Used >= int64(20*4096) {
		t.Fatalf("a cancelled measurement did not stop early: %+v", u)
	}
	if len(u.Warnings) != 1 || u.Warnings[0] != "truncated" {
		t.Fatalf("warnings = %v, want [truncated]", u.Warnings)
	}
}

func TestContextDirCancelBeforeStart(t *testing.T) {
	dir := t.TempDir()
	writeDirFile(t, dir, "state.bin", 4096)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	u := measureOneCtx(t, ctx, DirSpec{Alias: "notes", Path: dir, LimitBytes: 7, MaxFiles: 100000, MaxDuration: time.Minute}, opts(t))
	if !u.Observed || u.Used != 0 || u.Limit != 7 || len(u.Warnings) != 1 || u.Warnings[0] != "truncated" {
		t.Fatalf("cancelled before start: %+v", u)
	}
}

func TestContextDirMaxDurationTruncates(t *testing.T) {
	dir := t.TempDir()
	writeDirFile(t, dir, "a", 16)
	tick := 0
	now := func() time.Time {
		tick++
		return fixed.Add(time.Duration(tick) * time.Second)
	}
	o := Options{Refuse: refuser(t, "/nonexistent-home"), Now: now}
	u := measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: 500 * time.Millisecond}, o)
	if !u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "truncated" {
		t.Fatalf("got %+v, want observed with truncated", u)
	}
}

func TestContextDirUnobservable(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := writeDirFile(t, base, "plain", 16)
	for name, path := range map[string]string{
		"missing":      filepath.Join(base, "nope"),
		"file":         file,
		"refused .ssh": filepath.Join(home, ".ssh"),
	} {
		t.Run(name, func(t *testing.T) {
			o := Options{Refuse: refuser(t, home), Now: func() time.Time { return fixed }}
			u := measureOne(t, DirSpec{Alias: "notes", Path: path, LimitBytes: 5, MaxFiles: 1000, MaxDuration: time.Minute}, o)
			if u.Observed || u.Used != 0 || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" || u.Limit != 5 {
				t.Fatalf("got %+v", u)
			}
		})
	}
}

func writeCounter(t *testing.T, dir, name string, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func measureCounterOne(t *testing.T, spec CounterSpec, o Options) CounterUsage {
	t.Helper()
	out := MeasureCounters([]CounterSpec{spec}, o)
	if len(out) != 1 {
		t.Fatalf("got %d rows", len(out))
	}
	return out[0]
}

func TestCounterValidAndLimitOverride(t *testing.T) {
	dir := t.TempDir()
	valid := `{"apiVersion":"cubit.context-counters/v0","used_tokens":45000,"limit_tokens":100000,"active_sessions":3,"updated_at":"2026-01-15T11:55:00Z"}`
	path := writeCounter(t, dir, "counter.json", valid)
	u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: path, StaleAfter: 10 * time.Minute}, opts(t))
	if !u.Observed || u.Used != 45000 || u.Limit != 100000 || u.ActiveSessions != 3 || len(u.Warnings) != 0 {
		t.Fatalf("valid counter: %+v", u)
	}
	u = measureCounterOne(t, CounterSpec{Alias: "harness", Path: path, LimitTokens: 75000, StaleAfter: 10 * time.Minute}, opts(t))
	if !u.Observed || u.Limit != 75000 {
		t.Fatalf("configured limit did not override: %+v", u)
	}
}

func TestCounterStaleness(t *testing.T) {
	dir := t.TempDir()
	path := writeCounter(t, dir, "counter.json", `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":1,"updated_at":"2026-01-15T11:00:00Z"}`)
	u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: path, LimitTokens: 10, StaleAfter: 10 * time.Minute}, opts(t))
	if u.Observed || u.Used != 0 || u.ActiveSessions != 0 || u.Limit != 10 || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
		t.Fatalf("stale counter: %+v", u)
	}
	u = measureCounterOne(t, CounterSpec{Alias: "harness", Path: path, StaleAfter: 2 * time.Hour}, opts(t))
	if !u.Observed || u.Used != 1 {
		t.Fatalf("fresh within stale_after: %+v", u)
	}
	// A file without updated_at is never stale.
	plain := writeCounter(t, dir, "plain.json", `{"apiVersion":"cubit.context-counters/v0","used_tokens":4,"limit_tokens":5,"active_sessions":0}`)
	u = measureCounterOne(t, CounterSpec{Alias: "harness", Path: plain, StaleAfter: time.Nanosecond}, Options{
		Refuse: refuser(t, "/nonexistent-home"), Now: func() time.Time { return fixed.Add(100 * time.Hour) },
	})
	if !u.Observed || u.Used != 4 {
		t.Fatalf("file without updated_at: %+v", u)
	}
}

func TestCounterMalformedIsUnobservable(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"not json":          `{`,
		"missing field":     `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"active_sessions":0}`,
		"extra seat name":   `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0,"seat":"operator"}`,
		"wrong apiVersion":  `{"apiVersion":"cubit.context-counters/v1","used_tokens":1,"limit_tokens":2,"active_sessions":0}`,
		"negative count":    `{"apiVersion":"cubit.context-counters/v0","used_tokens":-1,"limit_tokens":2,"active_sessions":0}`,
		"fractional count":  `{"apiVersion":"cubit.context-counters/v0","used_tokens":1.5,"limit_tokens":2,"active_sessions":0}`,
		"string count":      `{"apiVersion":"cubit.context-counters/v0","used_tokens":"1","limit_tokens":2,"active_sessions":0}`,
		"offset timestamp":  `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0,"updated_at":"2026-01-15T11:55:00+02:00"}`,
		"text in updated":   `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0,"updated_at":"not-a-timestamp"}`,
		"trailing document": `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0} {}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeCounter(t, dir, strings.ReplaceAll(name, " ", "-")+".json", body)
			u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: path, StaleAfter: 10 * time.Minute}, opts(t))
			if u.Observed || u.Used != 0 || u.ActiveSessions != 0 || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
				t.Fatalf("got %+v", u)
			}
		})
	}
}

func TestCounterOverCapIsUnobservable(t *testing.T) {
	dir := t.TempDir()
	body := `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0}` +
		strings.Repeat(" ", MaxCounterBytes)
	path := writeCounter(t, dir, "big.json", body)
	u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: path}, opts(t))
	if u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
		t.Fatalf("oversize counter: %+v", u)
	}
}

func TestCounterRefusedAndBadPath(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0}`
	refused := writeCounter(t, filepath.Join(home, ".ssh"), "counter.json", body)
	o := Options{Refuse: refuser(t, home), Now: func() time.Time { return fixed }}
	for name, path := range map[string]string{
		"refused":   refused,
		"relative":  "counter.json",
		"missing":   filepath.Join(base, "missing.json"),
		"directory": base,
	} {
		t.Run(name, func(t *testing.T) {
			u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: path}, o)
			if u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
				t.Fatalf("got %+v", u)
			}
		})
	}
}
