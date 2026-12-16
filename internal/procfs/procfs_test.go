package procfs

import (
	"errors"
	"path/filepath"
	"testing"
)

const kb = 1024

func fixture(name string) FS { return New(filepath.Join(fixturesDir, name)) }

func TestMeminfo(t *testing.T) {
	m, err := fixture("rhel9").Meminfo()
	if err != nil {
		t.Fatal(err)
	}
	if m.SwapTotal != 8388604*kb || m.SwapFree != 4194300*kb || m.SwapUsed() != 4194304*kb {
		t.Errorf("swap: %+v", m)
	}
	if m.MemTotal != 16252928*kb || m.MemAvailable != 3145728*kb || m.Shmem != 409600*kb {
		t.Errorf("mem: %+v", m)
	}
	if m.Zswap != nil {
		t.Error("rhel9 has no zswap lines")
	}
	z, err := fixture("zram").Meminfo()
	if err != nil {
		t.Fatal(err)
	}
	if z.Zswap == nil || z.Zswapped == nil {
		t.Error("zram fixture should report zswap")
	}
	if _, err := New(t.TempDir()).Meminfo(); err == nil {
		t.Error("missing meminfo: want error")
	}
}

func TestSwaps(t *testing.T) {
	d, err := fixture("zram").Swaps()
	if err != nil {
		t.Fatal(err)
	}
	want := SwapDevice{Name: "/dev/zram0", Type: "partition", Size: 8388604 * kb, Used: 1048576 * kb, Priority: 100, Zram: true}
	if len(d) != 1 || d[0] != want {
		t.Errorf("got %+v", d)
	}
	none, err := fixture("noswap").Swaps()
	if err != nil || len(none) != 0 {
		t.Errorf("noswap: %v %v", none, err)
	}
	d8, _ := fixture("rhel8").Swaps()
	if len(d8) != 1 || d8[0].Zram || d8[0].Priority != -2 {
		t.Errorf("rhel8: %+v", d8)
	}
}

func TestVmstat(t *testing.T) {
	v, err := fixture("rhel9").Vmstat()
	if err != nil || v.PswpIn != 1203344 || v.PswpOut != 5501231 {
		t.Errorf("got %+v, %v", v, err)
	}
}

func TestPressure(t *testing.T) {
	p, err := fixture("rhel9").Pressure()
	if err != nil || p == nil || p.SomeAvg10 != 3.4 || p.FullAvg10 != 1.1 {
		t.Errorf("rhel9: %+v %v", p, err)
	}
	p, err = fixture("rhel8").Pressure()
	if err != nil || p != nil {
		t.Errorf("rhel8 has no PSI: %+v %v", p, err)
	}
}

func TestHidePID(t *testing.T) {
	for name, want := range map[string]bool{"hidepid": true, "rhel9": false, "rhel8": false} {
		got, err := fixture(name).HidePID()
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}

func TestCgroupVersion(t *testing.T) {
	for name, want := range map[string]int{"rhel9": 2, "rhel8": 1, "zram": 2} {
		if got := fixture(name).CgroupVersion(); got != want {
			t.Errorf("%s: got %d, want %d", name, got, want)
		}
	}
	if got := New(t.TempDir()).CgroupVersion(); got != 0 {
		t.Errorf("empty root: got %d", got)
	}
}

func TestUsers(t *testing.T) {
	u, err := fixture("rhel9").Users()
	if err != nil || u[0] != "root" || u[1001] != "app" || u[26] != "postgres" {
		t.Errorf("got %v, %v", u, err)
	}
}

func TestPIDs(t *testing.T) {
	pids, err := fixture("hidepid").PIDs()
	if err != nil || len(pids) != 2 {
		t.Errorf("got %v, %v", pids, err)
	}
}

func TestProcess(t *testing.T) {
	f := fixture("rhel9")
	tests := []struct {
		pid  int
		want Process
	}{
		{2211, Process{PID: 2211, StartTicks: 12000, Name: "java", UID: 1001, RSS: 3355443 * kb, Swap: 1992294 * kb, HasMemory: true, Cgroup: "/system.slice/orders.service"}},
		{2, Process{PID: 2, StartTicks: 100, Name: "kthreadd", Cgroup: "/"}},
		{5120, Process{PID: 5120, StartTicks: 360000, Name: "(sd-pam)", UID: 1000, RSS: 4096 * kb, Swap: 2048 * kb, HasMemory: true, Cgroup: "/user.slice/user-1000.slice/user@1000.service/init.scope"}},
		{5200, Process{PID: 5200, StartTicks: 370000, Name: "tmux: server", UID: 1000, RSS: 8192 * kb, Swap: 4096 * kb, HasMemory: true, Cgroup: "/user.slice/user-1000.slice/session-3.scope"}},
	}
	for _, tt := range tests {
		got, err := f.Process(tt.pid)
		if err != nil || got != tt.want {
			t.Errorf("pid %d:\n got %+v, %v\nwant %+v", tt.pid, got, err, tt.want)
		}
	}
	// v1 picks the memory controller line.
	p, err := fixture("rhel8").Process(981)
	if err != nil || p.Cgroup != "/system.slice/postgresql.service" {
		t.Errorf("rhel8 cgroup: %q, %v", p.Cgroup, err)
	}
	if _, err := f.Process(99999); !errors.Is(err, ErrGone) {
		t.Errorf("missing pid: got %v, want ErrGone", err)
	}
}

func TestCgroupSwap(t *testing.T) {
	s, ok := fixture("rhel9").CgroupSwap("/system.slice/orders.service", 2)
	if !ok || s.Current != 1992294*kb || s.Peak == nil || *s.Peak != 2500000000 {
		t.Errorf("rhel9: %+v %v", s, ok)
	}
	s, ok = fixture("rhel8").CgroupSwap("/system.slice/orders.service", 1)
	if !ok || s.Current != 1572864*kb || s.Peak != nil {
		t.Errorf("rhel8: %+v %v", s, ok)
	}
	if _, ok := fixture("rhel9").CgroupSwap("/system.slice/nope.service", 2); ok {
		t.Error("missing cgroup: want ok=false")
	}
	if _, ok := fixture("rhel9").CgroupSwap("/../../etc", 2); ok {
		t.Error("path must stay under /sys/fs/cgroup")
	}
}

func TestServiceName(t *testing.T) {
	for in, want := range map[string]string{
		"/system.slice/nginx.service":                              "nginx.service",
		"/user.slice/user-1000.slice/user@1000.service/init.scope": "user@1000.service",
		"/init.scope":   "init.scope",
		"/":             "-",
		"":              "-",
		"/swtest.scope": "swtest.scope",
	} {
		if got := ServiceName(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestParseStartTicks(t *testing.T) {
	if _, err := parseStartTicks("12 (x) S 1"); err == nil {
		t.Error("short stat: want error")
	}
	if _, err := parseStartTicks("garbage"); err == nil {
		t.Error("no paren: want error")
	}
}

func TestUnescapeOctal(t *testing.T) {
	if got := unescapeOctal(`/swap\040file`); got != "/swap file" {
		t.Errorf("got %q", got)
	}
	if got := unescapeOctal(`/a\04`); got != `/a\04` {
		t.Errorf("truncated escape: got %q", got)
	}
}

func TestCmdline(t *testing.T) {
	f := fixture("rhel9")
	if got, err := f.Cmdline(982); err != nil || got != "postgres: checkpointer" {
		t.Errorf("982: %q, %v", got, err)
	}
	if got, err := f.Cmdline(2211); err != nil || got != "java -Xmx4g -jar /opt/orders/orders.jar" {
		t.Errorf("2211: %q, %v", got, err)
	}
	if got, err := f.Cmdline(2); err != nil || got != "" {
		t.Errorf("kernel thread: %q, %v", got, err)
	}
}

func TestSmapsRollup(t *testing.T) {
	r, err := fixture("rhel9").SmapsRollup(2211)
	want := SmapsRollup{RSS: 3355443 * kb, PSS: (3355443 - 2000) * kb, Swap: 1992294 * kb, SwapPSS: 1990000 * kb}
	if err != nil || r != want {
		t.Errorf("got %+v, %v", r, err)
	}
	if _, err := fixture("rhel9").SmapsRollup(981); !errors.Is(err, ErrGone) {
		t.Errorf("no smaps_rollup file: got %v, want ErrGone", err)
	}
}
