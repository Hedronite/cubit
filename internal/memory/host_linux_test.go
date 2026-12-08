//go:build linux

package memory

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func linuxFiles(files map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		body, ok := files[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(body), nil
	}
}

func TestLinuxHostParsesMeminfoAndPressure(t *testing.T) {
	files := map[string]string{
		"/proc/meminfo": `MemTotal:       16000000 kB
MemFree:         1000000 kB
MemAvailable:    4000000 kB
Buffers:          100000 kB
Cached:          2000000 kB
SwapTotal:       2000000 kB
SwapFree:        1500000 kB
Compressed:       250000 kB
`,
		"/proc/pressure/memory": "some avg10=12.50 avg60=1.00 avg300=0.10 total=100\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n",
	}
	host, err := (&LinuxReader{ReadFile: linuxFiles(files)}).ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	want := Host{
		Total: 16_000_000 * 1024, Available: 4_000_000 * 1024, Used: 12_000_000 * 1024,
		SwapTotal: 2_000_000 * 1024, SwapUsed: 500_000 * 1024, Compressed: 250_000 * 1024,
		CompressedKnown: true, Pressure: "warn",
	}
	if host != want {
		t.Fatalf("host = %+v, want %+v", host, want)
	}
}

func TestLinuxHostFallsBackAndReportsUnknownPressure(t *testing.T) {
	files := map[string]string{
		"/proc/meminfo": "MemTotal: 1000 kB\nMemFree: 200 kB\nBuffers: 100 kB\nCached: 300 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n",
	}
	host, err := (&LinuxReader{ReadFile: linuxFiles(files)}).ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	if host.Available != 600*1024 || host.Used != 400*1024 || host.Pressure != "unknown" {
		t.Fatalf("%+v", host)
	}
	if _, err := (&LinuxReader{ReadFile: linuxFiles(map[string]string{})}).ReadHost(); err == nil {
		t.Fatal("missing meminfo accepted")
	}
}

func TestLinuxHostRejectsNoTotal(t *testing.T) {
	_, err := (&LinuxReader{ReadFile: linuxFiles(map[string]string{"/proc/meminfo": "MemFree: 1 kB\n"})}).ReadHost()
	if err == nil {
		t.Fatal("meminfo without MemTotal accepted")
	}
}

func TestLinuxListerReadsOnlyCommStatmAndUid(t *testing.T) {
	root := t.TempDir()
	for pid, comm := range map[string]string{"100": "cargo\n", "200": "mystery\n", "300": "rustc\n"} {
		dir := filepath.Join(root, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "statm"), []byte("100 2 0 0 0 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// A banned file that must never be opened.
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte("secret argv"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	requested := []string{}
	l := &LinuxLister{
		Root: root,
		ReadDir: func(name string) ([]os.DirEntry, error) {
			return os.ReadDir(name)
		},
		ReadFile: func(name string) ([]byte, error) {
			requested = append(requested, name)
			return os.ReadFile(name)
		},
		Stat:     os.Stat,
		PageSize: 4096,
	}
	procs, err := l.Processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 3 {
		t.Fatalf("processes = %+v", procs)
	}
	for _, p := range procs {
		if p.RSS != 2*4096 {
			t.Errorf("%s rss = %d", p.Base, p.RSS)
		}
	}
	for _, name := range requested {
		for _, banned := range []string{"cmdline", "environ", "cwd"} {
			if strings.Contains(name, banned) {
				t.Errorf("opened a banned file: %s", name)
			}
		}
	}
	if !slices.ContainsFunc(procs, func(p Process) bool { return p.Base == "cargo" }) {
		t.Error("comm basename missing")
	}
}
