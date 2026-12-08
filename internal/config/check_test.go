package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cfgFor(t *testing.T, roots string) *Config {
	t.Helper()
	cfg, fs := Parse([]byte("apiVersion: cubit.config/v0\n" + roots))
	if cfg == nil {
		t.Fatalf("%+v", fs)
	}
	return cfg
}

func has(fs []Finding, sev, sub string) bool {
	for _, f := range fs {
		if f.Severity == sev && strings.Contains(f.Message, sub) {
			return true
		}
	}
	return false
}

func tmpDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestExpandPath(t *testing.T) {
	for in, want := range map[string]string{"/a/b/": "/a/b", "~/x/y": "/home/user/x/y", "//a///b": "/a/b"} {
		if got, err := ExpandPath(in, "/home/user"); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"/a/../b", "/a/./b", "~/../x", "rel/path", ""} {
		if _, err := ExpandPath(in, "/home/user"); err == nil {
			t.Errorf("%q should be rejected", in)
		}
	}
	if _, err := ExpandPath("~/x", ""); err == nil {
		t.Error("~/ needs a home")
	}
}

func TestCheckReportsEveryProblemAtOnce(t *testing.T) {
	d := tmpDir(t)
	os.MkdirAll(filepath.Join(d, "a", "inner"), 0o755)
	os.MkdirAll(filepath.Join(d, "b"), 0o755)
	os.MkdirAll(filepath.Join(d, ".ssh", "ws"), 0o755)
	os.Symlink(filepath.Join(d, "b"), filepath.Join(d, "blink"))
	cfg := cfgFor(t, `scan:
  interval: 10s
roots:
  - {alias: one, path: `+d+`/a, mode: workspace-root}
  - {alias: one, path: `+d+`/b, mode: target-dir, max_duration: 20s}
  - {alias: inner, path: `+d+`/a/inner, mode: sccache}
  - {alias: link, path: `+d+`/blink, mode: cargo-home}
  - {alias: secret, path: `+d+`/.ssh/ws, mode: workspace-root}
  - {alias: tilde, path: ~/x/../y, mode: sccache}
`)
	fs := Check(cfg, "/home/user")
	for _, want := range []struct{ sev, sub string }{
		{Error, "scan.interval '10s' is below the 30s floor"},
		{Error, "roots[1].alias 'one' is already used by roots[0]"},
		{Error, "max_duration '20s' is not under scan.interval"},
		{Error, "lies inside"},
		{Error, "resolves to the same directory"},
		{Error, "inside a builtin refuse-list prefix"},
	} {
		if !has(fs, want.sev, want.sub) {
			t.Errorf("missing %s %q in %+v", want.sev, want.sub, fs)
		}
	}
	if !HasErrors(fs) {
		t.Fatal("no errors")
	}
	// A refused root's message names the class, never the path.
	for _, f := range fs {
		if strings.Contains(f.Message, ".ssh") {
			t.Errorf("a finding names a refused path: %q", f.Message)
		}
	}
}

func TestCheckLinesPointAtTheRoot(t *testing.T) {
	d := tmpDir(t)
	cfg := cfgFor(t, "roots:\n  - {alias: a, path: "+d+", mode: sccache}\n  - {alias: a, path: "+d+"/x, mode: sccache}\n")
	for _, f := range Check(cfg, "/h") {
		if strings.Contains(f.Message, "already used") && f.Line != 4 {
			t.Errorf("duplicate alias reported at line %d, want 4: %+v", f.Line, f)
		}
	}
}

func TestCheckInfoAndWarnings(t *testing.T) {
	d := tmpDir(t)
	os.MkdirAll(filepath.Join(d, "tgt", "debug"), 0o755)
	os.MkdirAll(filepath.Join(d, "home", ".ssh"), 0o755)
	cfg := cfgFor(t, `roots:
  - {alias: looks-like-target, path: `+d+`/tgt, mode: workspace-root}
  - {alias: missing, path: `+d+`/nope, mode: sccache}
  - {alias: homeish, path: `+d+`/home, mode: workspace-root}
`)
	fs := Check(cfg, d+"/home") // home is the "homeish" root, so ~/.ssh lies inside it
	if HasErrors(fs) {
		t.Fatalf("%+v", fs)
	}
	if !has(fs, Warning, "looks like one target dir") || !has(fs, Warning, "root_missing") {
		t.Errorf("warnings: %+v", fs)
	}
	if !has(fs, Info, `builtin refuse prefix applies under this root`) {
		t.Errorf("a refused prefix inside a root is legal, reported as info: %+v", fs)
	}
	if !has(fs, Info, "mode workspace-root") {
		t.Errorf("each root's mode is echoed: %+v", fs)
	}
}

func TestCheckNamesDuplicateSlug(t *testing.T) {
	d := tmpDir(t)
	cfg := cfgFor(t, "roots:\n  - alias: a\n    path: "+d+"\n    mode: workspace-root\n    names:\n      x/one: same\n      x/two: same\n      Foo: bar\n      bar: other\n")
	if fs := Check(cfg, "/h"); !has(fs, Error, "both declare the slug") || !has(fs, Error, "equals the derived label") {
		t.Errorf("%+v", fs)
	}
}

func TestRefuseVaultAndExtraAreChecked(t *testing.T) {
	d := tmpDir(t)
	os.MkdirAll(filepath.Join(d, "vault", "ws"), 0o755)
	cfg := cfgFor(t, "refuse:\n  vault: "+d+"/vault\nroots:\n  - {alias: a, path: "+d+"/vault/ws, mode: sccache}\n")
	if fs := Check(cfg, "/h"); !has(fs, Error, "inside a config refuse-list prefix") {
		t.Errorf("%+v", fs)
	}
}

func TestLabel(t *testing.T) {
	cases := map[string]string{
		"app":               "app",
		"App/Core":          "app/core",
		"my project/x":      "my_project/x",
		"café":              "caf__", // two UTF-8 bytes, two underscores
		"a b/a_b":           "a_b/a_b",
		"weird\xff\x00name": "weird__name",
		"UPPER.case-1_2":    "upper.case-1_2",
	}
	for in, want := range cases {
		if got := Label(in); got != want {
			t.Errorf("Label(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a/", 40)
	if got := Label(long); len(got) > 64 || strings.HasSuffix(got, "/") {
		t.Errorf("long: %q", got)
	}
	// Suffixed stays within 64 bytes, is stable, and differs by path.
	s1, s2 := Suffixed(strings.Repeat("x", 64), "p/one", 8), Suffixed(strings.Repeat("x", 64), "p/two", 8)
	if len(s1) != 64 || s1 == s2 || s1 != Suffixed(strings.Repeat("x", 64), "p/one", 8) {
		t.Errorf("suffixes: %q %q", s1, s2)
	}
}

func FuzzLabel(f *testing.F) {
	for _, s := range []string{"app", "a/b/c", "My Proj/ü", "\xff", strings.Repeat("a/", 50), "a//b", "..", "x/./y"} {
		f.Add(s)
	}
	pat := regexpWorkspace()
	f.Fuzz(func(t *testing.T, rel string) {
		got := Label(rel)
		if len(got) > MaxLabel {
			t.Fatalf("%q is %d bytes", got, len(got))
		}
		if strings.HasPrefix(got, "/") || strings.HasSuffix(got, "/") && got != "" {
			// a leading or trailing slash only comes from a malformed rel path
			if !strings.HasPrefix(rel, "/") && !strings.HasSuffix(rel, "/") && !strings.Contains(rel, "//") {
				t.Fatalf("Label(%q) = %q", rel, got)
			}
		}
		clean := !strings.HasPrefix(rel, "/") && !strings.HasSuffix(rel, "/") && !strings.Contains(rel, "//") && rel != ""
		for _, c := range strings.Split(rel, "/") {
			if c == "." || c == ".." {
				clean = false
			}
		}
		if clean {
			if !pat.MatchString(got) {
				t.Fatalf("Label(%q) = %q does not match the schema pattern", rel, got)
			}
			if sfx := Suffixed(got, rel, 8); len(sfx) > MaxLabel || !pat.MatchString(sfx) {
				t.Fatalf("Suffixed(%q) = %q", got, sfx)
			}
		}
	})
}

func TestCheckSaysWhenAWorkspaceRootIsItselfAWorkspace(t *testing.T) {
	d := tmpDir(t)
	os.MkdirAll(filepath.Join(d, "target"), 0o755)
	os.WriteFile(filepath.Join(d, "Cargo.toml"), []byte("x"), 0o644)
	cfg := cfgFor(t, "roots:\n  - {alias: solo, path: "+d+", mode: workspace-root}\n  - {alias: fine, path: "+d+"/target, mode: target-dir}\n")
	var got []Finding
	for _, f := range Check(cfg, "/home/user") {
		if f.Code == CodeRootIsWorkspace {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].Severity != Warning || !strings.Contains(got[0].Fix, "target-dir root at the target/ directory inside root 'solo'") {
		t.Errorf("%+v", got)
	}
}

func TestVolumesAndMemoryParse(t *testing.T) {
	doc := `apiVersion: cubit.config/v0
roots:
  - {alias: r, path: /srv/r, mode: sccache}
volumes:
  - {alias: scratch, path: /srv/scratch}
  - {alias: cache-disk, path: ~/cache}
memory:
  enabled: true
  top_owners: 4
  owner_map: {cargo: builder, node: node}
`
	cfg, fs := Parse([]byte(doc))
	if cfg == nil {
		t.Fatalf("%+v", fs)
	}
	if len(cfg.Volumes) != 2 || cfg.Volumes[0].Alias != "scratch" || cfg.Volumes[1].Path != "~/cache" {
		t.Errorf("volumes = %+v", cfg.Volumes)
	}
	if cfg.Memory == nil || !cfg.Memory.Enabled || cfg.Memory.TopOwners != 4 || cfg.Memory.OwnerMap["cargo"] != "builder" {
		t.Errorf("memory = %+v", cfg.Memory)
	}

	bad := map[string]string{
		"too many top owners":    strings.Replace(doc, "top_owners: 4", "top_owners: 17", 1),
		"top owners below zero":  strings.Replace(doc, "top_owners: 4", "top_owners: -1", 1),
		"owner key with slash":   strings.Replace(doc, "cargo: builder", "cargo/bin: builder", 1),
		"owner key with dot-dot": strings.Replace(doc, "cargo: builder", "..: builder", 1),
		"owner value not a slug": strings.Replace(doc, "cargo: builder", "cargo: Builder", 1),
		"memory without enabled": strings.Replace(doc, "  enabled: true\n", "", 1),
		"volume path relative":   strings.Replace(doc, "/srv/scratch", "relative/scratch", 1),
		"volume alias uppercase": strings.Replace(doc, "alias: scratch", "alias: Scratch", 1),
		"empty owner map key":    strings.Replace(doc, "cargo: builder", `"": builder`, 1),
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			if cfg, fs := Parse([]byte(body)); cfg != nil || !HasErrors(fs) {
				t.Fatalf("cfg %+v findings %+v", cfg, fs)
			}
		})
	}
}

func TestCheckVolumes(t *testing.T) {
	d := tmpDir(t)
	for _, name := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(d, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d, "b"), filepath.Join(d, "blink")); err != nil {
		t.Fatal(err)
	}
	body := `roots:
  - {alias: r, path: ` + d + `/a, mode: sccache}
volumes:
  - {alias: dup, path: ` + d + `/a}
  - {alias: dup, path: ` + d + `/b}
  - {alias: same, path: ` + d + `/blink}
  - {alias: gone, path: ` + d + `/missing}
  - {alias: afile, path: ` + d + `/file}
  - {alias: refused, path: ` + d + `/secret}
refuse:
  extra: [` + d + `/secret]
`
	cfg := cfgFor(t, body)
	fs := Check(cfg, "/home/user")
	for _, want := range []struct{ sev, sub string }{
		{Error, "is already used by volumes[0]"},
		{Error, "resolves to the same directory as volumes[1]"},
		{Error, "does not exist"},
		{Error, "is not a directory"},
		{Error, "sits inside a config refuse-list prefix"},
	} {
		if !has(fs, want.sev, want.sub) {
			t.Errorf("missing %s %q in %+v", want.sev, want.sub, fs)
		}
	}
}
