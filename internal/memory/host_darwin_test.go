//go:build darwin

package memory

import (
	"encoding/binary"
	"os"
	"testing"
)

func u64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

func u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func TestDarwinHostParsesSysctl(t *testing.T) {
	values := map[string][]byte{
		"vm.page_free_count":                  u32(100),
		"vm.page_speculative_count":           u32(50),
		"vm.page_purgeable_count":             u32(25),
		"vm.page_compressor_count":            u32(10),
		"kern.memorystatus_vm_pressure_level": u32(2),
		"vm.swapusage":                        append(append(append(u64(2000), u64(1500)...), u64(500)...), u32(4096)...),
	}
	r := &DarwinReader{
		SysctlUint64: func(string, ...int) (uint64, error) { return 8 << 30, nil },
		SysctlRaw: func(name string, _ ...int) ([]byte, error) {
			if v, ok := values[name]; ok {
				return v, nil
			}
			return nil, os.ErrNotExist
		},
		PageSize: func() int { return 4096 },
	}
	host, err := r.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	available := int64((100 + 50 + 25) * 4096)
	want := Host{
		Total: 8 << 30, Available: available, Used: (8 << 30) - available,
		SwapTotal: 2000, SwapUsed: 500, Compressed: 10 * 4096, Pressure: "warn",
	}
	if host != want {
		t.Fatalf("host = %+v, want %+v", host, want)
	}
}

func TestDarwinPressureLevels(t *testing.T) {
	for level, want := range map[int32]string{1: "normal", 2: "warn", 4: "critical", 3: "unknown", 0: "unknown"} {
		if got := darwinPressure(level); got != want {
			t.Errorf("level %d = %q, want %q", level, got, want)
		}
	}
}

func TestDarwinHostLive(t *testing.T) {
	host, err := NewDarwinReader().ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	if host.Total <= 0 || host.Used < 0 || host.Available < 0 || host.Available > host.Total {
		t.Fatalf("%+v", host)
	}
	switch host.Pressure {
	case "normal", "warn", "critical", "unknown":
	default:
		t.Fatalf("pressure %q", host.Pressure)
	}
	procs, err := NewDarwinLister().Processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) == 0 {
		t.Fatal("no processes")
	}
	for _, p := range procs {
		if p.Base == "" {
			t.Fatal("empty basename")
		}
	}
}
