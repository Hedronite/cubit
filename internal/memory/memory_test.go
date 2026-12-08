package memory

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

type fakeHost struct {
	host Host
	err  error
}

func (f fakeHost) ReadHost() (Host, error) { return f.host, f.err }

type fakeProcs []Process

func (f fakeProcs) Processes() ([]Process, error) { return []Process(f), nil }

type badProcs struct{}

func (badProcs) Processes() ([]Process, error) { return nil, errors.New("no access") }

func TestCollectUnobservable(t *testing.T) {
	for name, reader := range map[string]HostReader{
		"nil":   nil,
		"error": fakeHost{err: errors.New("no /proc")},
	} {
		t.Run(name, func(t *testing.T) {
			s := Collect(reader, fakeProcs{}, 4, nil)
			if s.Observed || s.Warnings == nil || s.Warnings[0] != "unobservable" || s.Owners != nil {
				t.Fatalf("%+v", s)
			}
		})
	}
}

func TestOwnerAttributionFoldsUnmappedAndTails(t *testing.T) {
	procs := fakeProcs{
		{Base: "cargo", UID: 501, RSS: 300},
		{Base: "node", UID: 501, RSS: 200},
		{Base: "mystery-tool", UID: 501, RSS: 400},
		{Base: "rustc", UID: 501, RSS: 100},
	}
	ownerMap := map[string]string{"cargo": "builder", "node": "node", "rustc": "builder"}
	s := Collect(fakeHost{host: Host{Total: 1000, Used: 600, Available: 400, Pressure: "normal"}}, procs, 1, ownerMap)
	if !s.Observed || s.Pressure != "normal" || !s.OwnersObserved {
		t.Fatalf("%+v", s)
	}
	// builder = 300 + 100 = 400, node = 200, unmapped = 400. Top one owner is
	// builder by a tie broken by slug? node 200 loses; other = 200 + 400.
	want := []OwnerUsage{{Owner: "builder", Used: 400}, {Owner: "other", Used: 600}}
	if !slices.Equal(s.Owners, want) {
		t.Fatalf("owners = %+v, want %+v", s.Owners, want)
	}
	for _, o := range s.Owners {
		if o.Owner == "mystery-tool" || o.Owner == "cargo" || o.Owner == "rustc" {
			t.Fatalf("a process basename reached the output: %+v", s.Owners)
		}
	}
}

func TestOwnerAttributionSortsTiesBySlug(t *testing.T) {
	s := Collect(fakeHost{host: Host{Total: 1, Pressure: "normal"}}, fakeProcs{
		{Base: "a", UID: 1, RSS: 50}, {Base: "b", UID: 1, RSS: 50}, {Base: "c", UID: 1, RSS: 10},
	}, 3, map[string]string{"a": "zeta", "b": "alpha", "c": "beta"})
	want := []OwnerUsage{{Owner: "alpha", Used: 50}, {Owner: "zeta", Used: 50}, {Owner: "beta", Used: 10}}
	if !slices.Equal(s.Owners, want) {
		t.Fatalf("owners = %+v, want %+v", s.Owners, want)
	}
}

func TestOwnerAttributionListErrorIsUnobservable(t *testing.T) {
	s := Collect(fakeHost{host: Host{Total: 1, Pressure: "normal"}}, badProcs{}, 4, nil)
	if !s.Observed || s.OwnersObserved || len(s.Owners) != 0 ||
		!slices.Contains(s.OwnerWarnings, "partial") || !slices.Contains(s.OwnerWarnings, "unobservable") {
		t.Fatalf("%+v", s)
	}
}

func TestOwnerAttributionZeroRSSIsUnobservable(t *testing.T) {
	s := Collect(fakeHost{host: Host{Total: 1, Pressure: "normal"}}, fakeProcs{{Base: "a", RSS: 0}}, 4, map[string]string{"a": "builder"})
	if !s.Observed || s.OwnersObserved || len(s.Owners) != 0 || !slices.Contains(s.OwnerWarnings, "unobservable") {
		t.Fatalf("%+v", s)
	}
}

func TestNoOwnerRowsWhenTopIsZero(t *testing.T) {
	s := Collect(fakeHost{host: Host{Total: 1, Pressure: "normal"}}, fakeProcs{{Base: "a", RSS: 50}}, 0, map[string]string{"a": "builder"})
	if len(s.Owners) != 0 {
		t.Fatalf("owners = %+v", s.Owners)
	}
}

func TestPressureFromAvg10(t *testing.T) {
	for avg, want := range map[float64]string{0: "normal", 9.99: "normal", 10: "warn", 49.9: "warn", 50: "critical"} {
		if got := pressureFromAvg10(avg); got != want {
			t.Errorf("avg10 %v = %q, want %q", avg, got, want)
		}
	}
}

func readSource(name string) (string, error) {
	b, err := os.ReadFile(name)
	return string(b), err
}

// TestNoForbiddenProcessFileIsNamed keeps the source honest even where a lister
// is not built on this platform.
func TestNoForbiddenProcessFileIsNamed(t *testing.T) {
	for _, f := range []string{"proc_linux.go", "proc_darwin.go"} {
		raw, err := readSource(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"cmdline", "environ", "cwd", "KERN_PROCARGS"} {
			if strings.Contains(raw, `"`+banned+`"`) || strings.Contains(raw, banned+"(") {
				t.Errorf("%s names %s", f, banned)
			}
		}
	}
}
