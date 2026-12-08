package volume

import (
	"errors"
	"testing"
)

func TestMeasure(t *testing.T) {
	got := Measure([]Probe{{Alias: "z", Path: "/z"}, {Alias: "a", Path: "/a"}}, func(path string) (Statfs, error) {
		if path == "/z" {
			return Statfs{Total: 1000, Free: 250, Available: 200}, nil
		}
		return Statfs{}, errors.New("no such mount")
	})
	want := []Usage{
		{Alias: "a", Observed: false, Warnings: []string{"unobservable"}},
		{Alias: "z", Total: 1000, Used: 750, Available: 200, Observed: true, Warnings: []string{}},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i].Alias != want[i].Alias || got[i].Total != want[i].Total || got[i].Used != want[i].Used ||
			got[i].Available != want[i].Available || got[i].Observed != want[i].Observed || len(got[i].Warnings) != len(want[i].Warnings) {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestMeasureClampsNegative(t *testing.T) {
	got := Measure([]Probe{{Alias: "v", Path: "/v"}}, func(string) (Statfs, error) {
		return Statfs{Total: 100, Free: 150, Available: -1}, nil
	})
	if len(got) != 1 || got[0].Used != 0 || got[0].Available != 0 || !got[0].Observed {
		t.Fatalf("%+v", got)
	}
}

func TestMeasureNilFunctionUsesPlatform(t *testing.T) {
	// Only the shape is pinned here: the platform call may fail in a container,
	// which is still one unobservable row.
	got := Measure([]Probe{{Alias: "v", Path: "/"}}, nil)
	if len(got) != 1 || got[0].Alias != "v" {
		t.Fatalf("%+v", got)
	}
}
