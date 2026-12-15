package scan

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Hedronite/cubit/internal/memory"
	"github.com/Hedronite/cubit/internal/volume"
)

type fakeHost struct{ host memory.Host }

func (f fakeHost) ReadHost() (memory.Host, error) { return f.host, nil }

type fakeProcs []memory.Process

func (f fakeProcs) Processes() ([]memory.Process, error) { return []memory.Process(f), nil }

func TestBuildResourcesSortedAndComplete(t *testing.T) {
	spec := Spec{
		Volumes: []VolumeSpec{{Alias: "zeta", Path: "/zeta"}, {Alias: "alpha", Path: "/alpha"}},
		Memory:  &MemorySpec{Enabled: true, TopOwners: 1, OwnerMap: map[string]string{"cargo": "builder", "node": "node"}},
	}
	env := Env{
		Statfs: func(path string) (volume.Statfs, error) {
			if path == "/zeta" {
				return volume.Statfs{}, errors.New("unmounted")
			}
			return volume.Statfs{Total: 1000, Free: 400, Available: 300}, nil
		},
		HostMemory: fakeHost{host: memory.Host{Total: 10_000, Used: 6000, Available: 4000, SwapTotal: 2000, SwapUsed: 500, Compressed: 100, Pressure: "normal"}},
		Processes:  fakeProcs{{Base: "cargo", RSS: 300}, {Base: "node", RSS: 200}, {Base: "mystery", RSS: 100}},
	}
	resources, state := buildResources(context.Background(), spec, env)
	if len(resources) != 5 {
		t.Fatalf("resources = %+v", resources)
	}
	want := []struct {
		kind, subject string
	}{
		{"memory", "builder"}, {"memory", "host"}, {"memory", "other"},
		{"volume", "alpha"}, {"volume", "zeta"},
	}
	for i := range want {
		if resources[i].ResourceKind != want[i].kind || resources[i].Subject != want[i].subject {
			t.Errorf("%d: %+v, want %s/%s", i, resources[i], want[i].kind, want[i].subject)
		}
	}
	if resources[4].Observed || len(resources[4].Warnings) != 1 || resources[4].Warnings[0] != "unobservable" {
		t.Errorf("unmounted volume: %+v", resources[4])
	}
	if resources[3].Used != 600 || resources[3].Available != 300 {
		t.Errorf("volume alpha: %+v", resources[3])
	}
	if state == nil || state.Pressure != "normal" || len(state.Owners) != 2 {
		t.Errorf("memory state: %+v", state)
	}
	for _, owner := range state.Owners {
		if owner.Owner == "mystery" {
			t.Errorf("an unmapped basename reached the state: %+v", state.Owners)
		}
	}
}

func TestBuildResourcesUnconfiguredIsNil(t *testing.T) {
	for name, spec := range map[string]Spec{
		"nothing":  {},
		"disabled": {Memory: &MemorySpec{Enabled: false}},
	} {
		t.Run(name, func(t *testing.T) {
			resources, state := buildResources(context.Background(), spec, Env{})
			if resources != nil || state != nil {
				t.Fatalf("%+v %+v", resources, state)
			}
		})
	}
}

func TestResourcesAreOmittedFromLegacyJSON(t *testing.T) {
	doc := &Document{APIVersion: APIVersion, GeneratedAt: "2026-01-15T12:00:00Z", Roots: []Root{}, Caps: DocCaps{MaxWorkers: 1, DepthGuard: 64}, Warnings: []Warning{}}
	out, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(`"resources"`)) || bytes.Contains(out, []byte(`"memory"`)) {
		t.Fatalf("legacy document carries a resource key:\n%s", out)
	}
	doc.Resources = []Resource{{ResourceKind: "volume", Subject: "v", Owner: "v", Warnings: []string{}, Observed: true}}
	out, err = doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"resources": [`) || strings.Contains(string(out), `"memory":`) {
		t.Fatalf("resources rendering:\n%s", out)
	}
}

func TestBuildResourcesOwnerRowsSignalUnobservableAndPartial(t *testing.T) {
	spec := Spec{Memory: &MemorySpec{Enabled: true, TopOwners: 2, OwnerMap: map[string]string{"cargo": "builder"}}}
	host := fakeHost{host: memory.Host{Total: 1000, Pressure: "normal"}}
	resources, _ := buildResources(context.Background(), spec, Env{HostMemory: host, Processes: fakeProcs{{Base: "cargo", RSS: 0}}})
	var owners *Resource
	for i := range resources {
		if resources[i].Subject == "owners" {
			owners = &resources[i]
		}
	}
	if owners == nil || owners.Observed || len(owners.Warnings) != 1 || owners.Warnings[0] != "unobservable" {
		t.Fatalf("owners row = %+v", owners)
	}
}

type partialProcs []memory.Process

func (p partialProcs) Processes() ([]memory.Process, error) { return []memory.Process(p), nil }
func (partialProcs) Partial() bool                          { return true }

func TestBuildResourcesPartialOwnerRow(t *testing.T) {
	spec := Spec{Memory: &MemorySpec{Enabled: true, TopOwners: 2, OwnerMap: map[string]string{"cargo": "builder"}}}
	resources, _ := buildResources(context.Background(), spec, Env{
		HostMemory: fakeHost{host: memory.Host{Total: 1000, Pressure: "normal"}},
		Processes:  partialProcs{{Base: "cargo", RSS: 10}},
	})
	var owners *Resource
	for i := range resources {
		if resources[i].Subject == "owners" {
			owners = &resources[i]
		}
	}
	if owners == nil || !owners.Observed || len(owners.Warnings) != 1 || owners.Warnings[0] != "partial" {
		t.Fatalf("owners row = %+v", owners)
	}
}
