package sampler

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
)

var t0 = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func proc(pid int, start uint64, name string, uid uint32, rssMB, swapMB uint64, cg string) procfs.Process {
	return procfs.Process{PID: pid, StartTicks: start, Name: name, UID: uid, RSS: rssMB * mb, Swap: swapMB * mb, HasMemory: true, Cgroup: cg}
}

func snap(at time.Time, swapUsedMB, pswpin, pswpout uint64, ps ...procfs.Process) Snapshot {
	s := Snapshot{
		Time:    at,
		Mem:     procfs.Meminfo{MemTotal: 16 << 30, SwapTotal: 1 << 30, SwapFree: 1<<30 - swapUsedMB*mb},
		Vm:      procfs.Vmstat{PswpIn: pswpin, PswpOut: pswpout},
		Procs:   map[Key]procfs.Process{},
		Cgroups: map[string]procfs.CgroupSwap{},
	}
	for _, p := range ps {
		s.Procs[Key{p.PID, p.StartTicks}] = p
	}
	return s
}

// The handoff's test 6: the victim fills RAM and goes idle, the hog grows
// and pushes the victim into swap. The hog must be named, not the victim.
func TestLikelyCauseNamesHogNotVictim(t *testing.T) {
	prev := snap(t0, 0, 0, 0,
		proc(445, 1, "python3", 1000, 300, 0, "/swtest.scope"),
		proc(446, 2, "python3", 1000, 6, 0, "/swtest.scope"))
	cur := snap(t0.Add(5*time.Second), 362, 5, 92160, // 360 MB out at 4 KB pages
		proc(445, 1, "python3", 1000, 1, 355, "/swtest.scope"),
		proc(446, 2, "python3", 1000, 416, 11, "/swtest.scope"))
	r := Build(prev, cur, DefaultOptions())

	if r.LikelyCause == nil || r.LikelyCause.PID != 446 {
		t.Fatalf("likely cause = %+v, want pid 446", r.LikelyCause)
	}
	if got := r.LikelyCause.MemoryChange; got != 421*mb {
		t.Errorf("memory change = %d MB, want 421", got/mb)
	}
	if r.Rows[0].PID != 445 {
		t.Errorf("top swap holder = %d, want the victim 445", r.Rows[0].PID)
	}
	if want := float64(92160*4096) / 5; r.SwapOutRate != want {
		t.Errorf("swap out rate = %v, want %v", r.SwapOutRate, want)
	}
}

func TestNoCauseWithoutSwapOut(t *testing.T) {
	prev := snap(t0, 100, 10, 10, proc(1, 1, "grower", 0, 100, 0, "/"))
	cur := snap(t0.Add(time.Second), 100, 10, 10, proc(1, 1, "grower", 0, 900, 0, "/"))
	if c := Build(prev, cur, DefaultOptions()).LikelyCause; c != nil {
		t.Errorf("no swap-out, want no cause; got %+v", c)
	}
}

func TestPIDReuseIsANewProcess(t *testing.T) {
	prev := snap(t0, 300, 0, 0, proc(7, 100, "old", 0, 10, 200, "/"))
	cur := snap(t0.Add(time.Second), 300, 0, 1000, proc(7, 999, "new", 0, 400, 0, "/"))
	r := Build(prev, cur, DefaultOptions())
	if r.LikelyCause == nil || r.LikelyCause.Name != "new" || r.LikelyCause.MemoryChange != 400*mb {
		t.Errorf("reused PID must not be diffed against the old process: %+v", r.LikelyCause)
	}
}

func TestStatus(t *testing.T) {
	o := DefaultOptions()
	pr := func(v float64) *procfs.Pressure { return &procfs.Pressure{SomeAvg10: v} }
	tests := []struct {
		name      string
		usedMB    uint64
		pressure  *procfs.Pressure
		pswpin    uint64 // pages in 1 s
		want, why string
	}{
		{"idle", 100, pr(0), 0, StatusOK, ""},
		{"half full", 600, pr(0), 0, StatusWarn, "swap above 50%"},
		{"nearly full", 900, pr(0), 0, StatusCrit, "swap above 80%"},
		{"pressure warn", 100, pr(6), 0, StatusWarn, "memory pressure 6.0%"},
		{"pressure crit", 100, pr(15), 0, StatusCrit, "memory pressure 15.0%"},
		{"full beats pressure warn", 900, pr(6), 0, StatusCrit, "swap above 80%"},
		{"no psi, quiet", 100, nil, 0, StatusOK, ""},
		{"no psi, swap-in warn", 100, nil, 2560, StatusWarn, "swap-in 10.0 MB/s"},
		{"no psi, swap-in crit", 100, nil, 12800, StatusCrit, "swap-in 50.0 MB/s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prev := snap(t0, tt.usedMB, 0, 0)
			cur := snap(t0.Add(time.Second), tt.usedMB, tt.pswpin, 0)
			cur.Pressure = tt.pressure
			r := Build(prev, cur, o)
			if r.Status != tt.want || r.StatusReason != tt.why {
				t.Errorf("got %s %q, want %s %q", r.Status, r.StatusReason, tt.want, tt.why)
			}
		})
	}
	none := snap(t0, 0, 0, 0)
	none.Mem.SwapTotal, none.Mem.SwapFree = 0, 0
	if r := Build(none, none, o); r.Status != StatusNone {
		t.Errorf("no swap: got %s", r.Status)
	}
}

func TestUnattributedAndOvercount(t *testing.T) {
	s := snap(t0, 500, 0, 0, proc(1, 1, "a", 0, 1, 300, "/"))
	r := Build(s, s, DefaultOptions())
	if r.UnattributedSwap != 200*mb {
		t.Errorf("unattributed = %d MB, want 200", r.UnattributedSwap/mb)
	}
	s = snap(t0, 100, 0, 0, proc(1, 1, "parent", 0, 1, 80, "/"), proc(2, 2, "child", 0, 1, 80, "/"))
	r = Build(s, s, DefaultOptions())
	if r.UnattributedSwap != 0 {
		t.Errorf("overcount must not go negative: %d", r.UnattributedSwap)
	}
	if !hasNote(r, "forked") {
		t.Errorf("want overcount note, got %q", r.Notes)
	}
}

func TestGrouping(t *testing.T) {
	ps := []procfs.Process{
		proc(10, 1, "worker", 1001, 100, 40, "/system.slice/reports.service"),
		proc(11, 1, "worker", 1001, 100, 30, "/system.slice/reports.service"),
		proc(12, 1, "nginx", 993, 10, 5, "/system.slice/nginx.service"),
		proc(13, 1, "idle", 993, 10, 0, "/system.slice/nginx.service"),
		{PID: 2, StartTicks: 1, Name: "kthreadd", Cgroup: "/"},
	}
	s := snap(t0, 100, 0, 0, ps...)
	s.Cgroups["/system.slice/reports.service"] = procfs.CgroupSwap{Current: 72 * mb}
	o := DefaultOptions()
	o.Users = map[uint32]string{1001: "app"}

	o.Group = GroupProcess
	if r := Build(s, s, o); len(r.Rows) != 3 || r.Rows[0].PID != 10 || r.Rows[0].User != "app" {
		t.Errorf("process: %+v", r.Rows)
	}

	o.Group = GroupService
	r := Build(s, s, o)
	if len(r.Rows) != 2 || r.Rows[0].Name != "reports.service" || r.Rows[0].Processes != 2 || r.Rows[0].Swap != 70*mb {
		t.Fatalf("service: %+v", r.Rows)
	}
	if r.Rows[0].KernelSwap == nil || *r.Rows[0].KernelSwap != 72*mb || r.Rows[0].PID != 0 {
		t.Errorf("service kernel swap: %+v", r.Rows[0])
	}
	if r.Rows[1].Processes != 2 || r.Rows[1].KernelSwap != nil {
		t.Errorf("nginx row: %+v", r.Rows[1])
	}

	o.Group = GroupUser
	r = Build(s, s, o)
	if len(r.Rows) != 2 || r.Rows[0].Name != "app" || r.Rows[1].Name != "993" {
		t.Errorf("user: %+v", r.Rows)
	}
}

func TestTakeFixtures(t *testing.T) {
	dir := "../../testdata/fixtures"
	for _, tt := range []struct {
		name    string
		procs   int
		euid    int
		partial bool
		status  string
	}{
		{"rhel9", 9, 1000, false, StatusWarn},
		{"rhel8", 6, 1000, false, StatusOK},
		{"noswap", 2, 1000, false, StatusNone},
		{"zram", 3, 1000, false, StatusOK},
		{"hidepid", 2, 1000, true, StatusWarn},
		{"hidepid", 2, 0, false, StatusWarn},
	} {
		s, err := Take(procfs.New(filepath.Join(dir, tt.name)), t0)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if len(s.Procs) != tt.procs {
			t.Errorf("%s: %d processes, want %d", tt.name, len(s.Procs), tt.procs)
		}
		o := DefaultOptions()
		o.EUID = tt.euid
		r := Build(s, s, o)
		if r.PartialView != tt.partial || r.Status != tt.status {
			t.Errorf("%s euid %d: partial=%v status=%s, want %v %s", tt.name, tt.euid, r.PartialView, r.Status, tt.partial, tt.status)
		}
	}
}

func hasNote(r Report, sub string) bool {
	for _, n := range r.Notes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}
