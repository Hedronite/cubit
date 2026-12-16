//go:build darwin

package memory

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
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
		SwapTotal: 2000, SwapUsed: 500, Pressure: "warn",
	}
	if host != want {
		t.Fatalf("host = %+v, want %+v", host, want)
	}
}

func TestDarwinHostSwapBoundaries(t *testing.T) {
	exact := append(append(u64(1000), u64(750)...), u64(250)...)
	for _, tc := range []struct {
		name      string
		swap      []byte
		swapErr   error
		wantTotal int64
		wantUsed  int64
	}{
		{name: "exact 24 bytes", swap: exact, wantTotal: 1000, wantUsed: 250},
		{name: "short", swap: exact[:23]},
		{name: "missing", swapErr: os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &DarwinReader{
				SysctlUint64: func(string, ...int) (uint64, error) { return 8 << 30, nil },
				SysctlRaw: func(name string, _ ...int) ([]byte, error) {
					if name == "vm.swapusage" {
						return tc.swap, tc.swapErr
					}
					return nil, os.ErrNotExist
				},
				PageSize: func() int { return 4096 },
			}
			host, err := r.ReadHost()
			if err != nil {
				t.Fatal(err)
			}
			if host.SwapTotal != tc.wantTotal || host.SwapUsed != tc.wantUsed || host.Pressure != "unknown" {
				t.Fatalf("host = %+v", host)
			}
		})
	}
}

func TestDarwinHostRejectsUnavailableLookups(t *testing.T) {
	r := &DarwinReader{
		SysctlUint64: func(string, ...int) (uint64, error) { return 0, nil },
		SysctlRaw:    func(string, ...int) ([]byte, error) { return nil, os.ErrNotExist },
		PageSize:     func() int { return 4096 },
	}
	if _, err := r.ReadHost(); err == nil {
		t.Fatal("zero hw.memsize accepted")
	}
	r.SysctlUint64 = func(string, ...int) (uint64, error) { return 8 << 30, errors.New("sysctl failed") }
	if _, err := r.ReadHost(); err == nil {
		t.Fatal("failed hw.memsize accepted")
	}
	r.SysctlUint64 = func(string, ...int) (uint64, error) { return 8 << 30, nil }
	r.PageSize = func() int { return 0 }
	if _, err := r.ReadHost(); err == nil {
		t.Fatal("zero page size accepted")
	}
}

func TestDarwinHostClampsAvailableToTotal(t *testing.T) {
	values := map[string][]byte{
		"vm.page_free_count":        u32(1 << 20),
		"vm.page_speculative_count": u32(1 << 20),
		"vm.page_purgeable_count":   u32(1 << 20),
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
	if host.Available != 8<<30 || host.Used != 0 {
		t.Fatalf("host = %+v", host)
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
	if host.CompressedKnown {
		t.Fatalf("compressed bytes read as known on this Darwin: %+v", host)
	}
	switch host.Pressure {
	case "normal", "warn", "critical", "unknown":
	default:
		t.Fatalf("pressure %q", host.Pressure)
	}
	lister := NewDarwinLister()
	procs, err := lister.Processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) == 0 {
		t.Fatal("no processes")
	}
	own := os.Getpid()
	var self *Process
	for i := range procs {
		p := &procs[i]
		if p.Base == "" || strings.ContainsRune(p.Base, 0) {
			t.Fatalf("bad basename %q", p.Base)
		}
		if p.PID == own {
			self = p
		}
	}
	if self == nil || self.RSS <= 0 {
		t.Fatalf("own process RSS not read: %+v", self)
	}
	s := Collect(NewDarwinReader(), lister, 1, map[string]string{self.Base: "self"})
	if !s.OwnersObserved {
		t.Fatalf("owners not observed: %+v", s)
	}
	found := false
	for _, owner := range s.Owners {
		if owner.Owner == "self" && owner.Used > 0 {
			found = true
		}
		if owner.Owner == self.Base {
			t.Fatalf("a process basename reached the output: %+v", s.Owners)
		}
	}
	if !found {
		t.Fatalf("owner_map did not match %q: %+v", self.Base, s.Owners)
	}
}

func TestDarwinListerCutsCommAtNUL(t *testing.T) {
	var k unix.KinfoProc
	k.Proc.P_pid = 42
	copy(k.Proc.P_comm[:], "sleep\x00ession\x00rap\x00")
	k.Eproc.Ucred.Uid = 501
	l := &DarwinLister{
		Kinfo: func() ([]unix.KinfoProc, error) { return []unix.KinfoProc{k}, nil },
		Resident: func(pid int) (int64, error) {
			if pid != 42 {
				t.Fatalf("pid = %d", pid)
			}
			return 1234, nil
		},
	}
	procs, err := l.Processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 1 || procs[0].Base != "sleep" || procs[0].RSS != 1234 || procs[0].UID != 501 {
		t.Fatalf("%+v", procs)
	}
	if l.Partial() {
		t.Fatal("partial with no error")
	}
}

func TestDarwinListerPartialWhenAProcessIsUnreadable(t *testing.T) {
	var a, b unix.KinfoProc
	a.Proc.P_pid, b.Proc.P_pid = 10, 11
	copy(a.Proc.P_comm[:], "alpha")
	copy(b.Proc.P_comm[:], "beta")
	l := &DarwinLister{
		Kinfo: func() ([]unix.KinfoProc, error) { return []unix.KinfoProc{a, b}, nil },
		Resident: func(pid int) (int64, error) {
			if pid == 11 {
				return 0, unix.EPERM
			}
			return 99, nil
		},
	}
	procs, err := l.Processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 1 || procs[0].Base != "alpha" || !l.Partial() {
		t.Fatalf("%+v partial=%v", procs, l.Partial())
	}
}
