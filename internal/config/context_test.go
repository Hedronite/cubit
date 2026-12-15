package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func findCode(fs []Finding, code string) *Finding {
	for i := range fs {
		if fs[i].Code == code {
			return &fs[i]
		}
	}
	return nil
}

func TestContextConfigDefaults(t *testing.T) {
	doc := "apiVersion: cubit.config/v0\nroots:\n  - {alias: r, path: /srv/r, mode: sccache}\ncontext:\n  dirs:\n    - {alias: notes, path: /srv/notes}\n  counters:\n    - {alias: harness, path: /srv/counter.json}\n"
	cfg, fs := Parse([]byte(doc))
	if cfg == nil || HasErrors(fs) {
		t.Fatalf("parse: %+v", fs)
	}
	if cfg.Context == nil || len(cfg.Context.Dirs) != 1 || len(cfg.Context.Counters) != 1 {
		t.Fatalf("context = %+v", cfg.Context)
	}
	d := cfg.Context.Dirs[0]
	if d.EffectiveMaxFiles() != DefaultMaxFiles || d.EffectiveMaxDuration() != DefaultMaxDuration {
		t.Errorf("dir defaults: %+v", d)
	}
	c := cfg.Context.Counters[0]
	if c.EffectiveStaleAfter() != DefaultContextStaleAfter {
		t.Errorf("counter default: %+v", c)
	}
}

func TestContextConfigRejects(t *testing.T) {
	base := "apiVersion: cubit.config/v0\nroots:\n  - {alias: r, path: /srv/r, mode: sccache}\n"
	cases := map[string]struct{ body, want string }{
		"unknown context key": {"context:\n  labels: x\n", "context.labels"},
		"unknown dir key":     {"context:\n  dirs:\n    - {alias: notes, path: /srv/n, label: x}\n", "context.dirs[0].label"},
		"unknown counter key": {"context:\n  counters:\n    - {alias: harness, path: /srv/c.json, seat: x}\n", "context.counters[0].seat"},
		"bad slug":            {"context:\n  dirs:\n    - {alias: Notes!, path: /srv/n}\n", "context.dirs[0].alias"},
		"relative path":       {"context:\n  dirs:\n    - {alias: notes, path: notes}\n", "context.dirs[0].path"},
		"bad max_duration":    {"context:\n  dirs:\n    - {alias: notes, path: /srv/n, max_duration: 1.5h}\n", "max_duration"},
		"bad stale_after":     {"context:\n  counters:\n    - {alias: harness, path: /srv/c.json, stale_after: soon}\n", "stale_after"},
		"max_files low":       {"context:\n  dirs:\n    - {alias: notes, path: /srv/n, max_files: 10}\n", "max_files"},
		"limit bytes zero":    {"context:\n  dirs:\n    - {alias: notes, path: /srv/n, limit_bytes: 0}\n", "limit_bytes"},
		"too many dirs":       {"context:\n  dirs:\n" + strings.Repeat("    - {alias: d, path: /srv/n}\n", 33), "context.dirs"},
		"context root mode":   {"roots:\n  - {alias: x, path: /srv/x, mode: context}\n", "mode"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			doc := base
			if name == "context root mode" {
				doc = "apiVersion: cubit.config/v0\n"
			}
			_, fs := Parse([]byte(doc + c.body))
			found := false
			for _, f := range fs {
				if strings.Contains(f.Message+" "+f.Field, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no finding mentions %q: %+v", c.want, fs)
			}
		})
	}
	// Bad context alias uses the slug grammar and suggests a slug.
	_, fs := Parse([]byte(base + "context:\n  dirs:\n    - {alias: Notes!, path: /srv/n}\n"))
	f := findCode(fs, CodeSlugPattern)
	if f == nil || !strings.Contains(f.Fix, "notes") {
		t.Fatalf("slug finding: %+v", fs)
	}
}

func TestContextCheckFindings(t *testing.T) {
	base := tmpDir(t)
	home := filepath.Join(base, "home")
	dir := filepath.Join(base, "notes")
	other := filepath.Join(base, "other")
	ssh := filepath.Join(home, ".ssh")
	for _, d := range []string{dir, other, ssh} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	counter := filepath.Join(base, "counter.json")
	if err := os.WriteFile(counter, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link.json")
	if err := os.Symlink(counter, link); err != nil {
		t.Fatal(err)
	}
	doc := "apiVersion: cubit.config/v0\n" +
		"roots:\n" +
		"  - {alias: r, path: " + dir + ", mode: sccache}\n" +
		"context:\n" +
		"  dirs:\n" +
		"    - {alias: notes, path: " + dir + "}\n" +
		"    - {alias: notes, path: " + other + "}\n" +
		"    - {alias: same, path: " + dir + "}\n" +
		"    - {alias: missing-dir, path: " + filepath.Join(base, "missing") + "}\n" +
		"    - {alias: file-dir, path: " + file + "}\n" +
		"    - {alias: refused-dir, path: " + ssh + "}\n" +
		"  counters:\n" +
		"    - {alias: harness, path: " + counter + "}\n" +
		"    - {alias: notes, path: " + counter + "}\n" +
		"    - {alias: missing-counter, path: " + filepath.Join(base, "missing.json") + "}\n" +
		"    - {alias: link-counter, path: " + link + "}\n" +
		"    - {alias: dir-counter, path: " + dir + "}\n"
	cfg, fs := Parse([]byte(doc))
	if cfg == nil || HasErrors(fs) {
		t.Fatalf("parse: %+v", fs)
	}
	fs = Check(cfg, home)
	want := map[string]bool{
		CodeDuplicateAlias: false, CodeSameRealPath: false, CodeContextMissing: false,
		CodeNotDirectory: false, CodeRefusedRoot: false, CodeContextFile: false,
	}
	for _, f := range fs {
		if _, ok := want[f.Code]; ok {
			want[f.Code] = true
		}
	}
	for code, seen := range want {
		if !seen {
			t.Errorf("no %s finding in %+v", code, fs)
		}
	}
	// Missing paths are warnings, not errors; the context block alone must not
	// make a config invalid.
	if HasErrors([]Finding{{Code: CodeContextMissing, Severity: Warning}}) {
		t.Error("warning counted as error")
	}
}

func TestContextMaxDurationAtIntervalIsAnError(t *testing.T) {
	base := tmpDir(t)
	dir := filepath.Join(base, "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := cfgFor(t, "scan: {interval: 60s}\nroots:\n  - {alias: r, path: "+dir+", mode: sccache}\ncontext:\n  dirs:\n    - {alias: notes, path: "+dir+", max_duration: 60s}\n")
	fs := Check(cfg, "/nonexistent-home")
	f := findCode(fs, CodeDurationGE)
	if f == nil || f.Severity != Error || f.Field != "context.dirs[0].max_duration" {
		t.Errorf("got %+v", fs)
	}
}

func TestContextMessagesHaveNoTrailingDot(t *testing.T) {
	base := tmpDir(t)
	wide := filepath.Join(base, "wide")
	home := filepath.Join(wide, "home")
	ssh := filepath.Join(home, ".ssh")
	for _, d := range []string{wide, ssh} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := cfgFor(t, "roots:\n  - {alias: r, path: "+wide+", mode: sccache}\n"+
		"context:\n"+
		"  dirs:\n"+
		"    - {alias: wide, path: "+wide+"}\n"+
		"    - {alias: missing-dir, path: "+filepath.Join(base, "missing")+"}\n"+
		"  counters:\n"+
		"    - {alias: missing-counter, path: "+filepath.Join(base, "missing.json")+"}\n")
	fs := Check(cfg, home)
	trailing := regexp.MustCompile(`context\.(dirs|counters)\[\d+\]\.($|[ '])`)
	saw := map[string]bool{}
	for _, f := range fs {
		if f.Code == CodeRefusedInside || f.Code == CodeContextMissing {
			saw[f.Code] = true
		}
		if trailing.MatchString(f.Message) {
			t.Errorf("%s message has a trailing dot after the index: %q", f.Code, f.Message)
		}
	}
	if !saw[CodeRefusedInside] || !saw[CodeContextMissing] {
		t.Fatalf("missing expected findings: %+v", fs)
	}
}
