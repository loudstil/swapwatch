package sampler

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
)

// SchemaVersion is the version of the JSON report. Bump it on any
// incompatible change.
const SchemaVersion = 1

// Group values.
const (
	GroupProcess = "process"
	GroupService = "service"
	GroupUser    = "user"
)

// Status values. The word always accompanies any colour.
const (
	StatusOK   = "OK"
	StatusWarn = "WARN"
	StatusCrit = "CRIT"
	StatusNone = "NONE" // no swap configured
)

const mb = 1 << 20

// Options control how two snapshots become a report.
type Options struct {
	Group    string
	PageSize uint64 // bytes per page, for pswpin/pswpout
	EUID     int
	Users    map[uint32]string

	WarnPercent  float64 // swap used, % of total
	CritPercent  float64
	WarnPressure float64 // memory pressure some avg10, %; CRIT at 3x
	// Used instead of pressure when the kernel does not track it, bytes/s.
	WarnSwapIn float64
	CritSwapIn float64
	// A process is named as the likely cause when its RAM+swap grew by at
	// least this many bytes while the system was swapping out.
	CauseMinGrowth uint64
}

// DefaultOptions are the blueprint's starting guesses.
func DefaultOptions() Options {
	return Options{
		Group:          GroupProcess,
		PageSize:       4096,
		WarnPercent:    50,
		CritPercent:    80,
		WarnPressure:   5,
		WarnSwapIn:     10 * mb,
		CritSwapIn:     50 * mb,
		CauseMinGrowth: 50 * mb,
	}
}

// Report is the result of one collection; it is also the JSON schema.
type Report struct {
	Schema          int       `json:"schema"`
	Version         string    `json:"version"`
	Host            string    `json:"host"`
	Time            time.Time `json:"time"`
	IntervalSeconds float64   `json:"interval_seconds"`

	Status       string `json:"status"`
	StatusReason string `json:"status_reason,omitempty"`

	SwapTotal       uint64              `json:"swap_total_bytes"`
	SwapUsed        uint64              `json:"swap_used_bytes"`
	SwapFree        uint64              `json:"swap_free_bytes"`
	SwapCached      uint64              `json:"swap_cached_bytes"`
	SwapUsedPercent float64             `json:"swap_used_percent"`
	SwapInRate      float64             `json:"swap_in_bytes_per_second"`
	SwapOutRate     float64             `json:"swap_out_bytes_per_second"`
	PressurePercent *float64            `json:"memory_pressure_percent"`
	MemTotal        uint64              `json:"ram_total_bytes"`
	MemAvailable    uint64              `json:"ram_available_bytes"`
	Zswap           *uint64             `json:"zswap_bytes,omitempty"`
	Zswapped        *uint64             `json:"zswapped_bytes,omitempty"`
	Devices         []procfs.SwapDevice `json:"devices"`
	CgroupVersion   int                 `json:"cgroup_version"`
	PartialView     bool                `json:"partial_view"`

	LikelyCause *Cause `json:"likely_cause"`

	Group          string `json:"group"`
	Rows           []Row  `json:"rows"`
	AttributedSwap uint64 `json:"attributed_swap_bytes"`
	// UnattributedSwap is used swap not in any process's VmSwap: mostly
	// shared memory and tmpfs. Never negative.
	UnattributedSwap uint64   `json:"unattributed_swap_bytes"`
	Notes            []string `json:"notes"`
}

// Cause is the process that grew most while the system swapped out. The
// biggest swap holder is often a victim, not the cause.
type Cause struct {
	PID          int     `json:"pid"`
	Name         string  `json:"name"`
	MemoryChange int64   `json:"memory_change_bytes"`
	Seconds      float64 `json:"seconds"`
}

// Row is one process, service or user.
type Row struct {
	Name       string `json:"name"`
	PID        int    `json:"pid,omitempty"`
	User       string `json:"user,omitempty"` // empty when a group spans users
	Processes  int    `json:"processes"`
	Swap       uint64 `json:"swap_bytes"`
	SwapChange int64  `json:"swap_change_bytes"`
	RAM        uint64 `json:"ram_bytes"`
	RAMChange  int64  `json:"ram_change_bytes"`
	// Service grouping only: the cgroup's own figures, which include
	// shared memory.
	KernelSwap     *uint64 `json:"kernel_swap_bytes,omitempty"`
	KernelSwapPeak *uint64 `json:"kernel_swap_peak_bytes,omitempty"`

	// ID is stable across samples for the same process, service or user,
	// so a screen can keep its selection. Members are the processes in the
	// row, sorted by PID. Neither is part of the JSON schema.
	ID      string `json:"-"`
	Members []Key  `json:"-"`
}

// Build compares prev with cur and produces a report.
func Build(prev, cur Snapshot, o Options) Report {
	dt := cur.Time.Sub(prev.Time).Seconds()
	r := Report{
		Schema:          SchemaVersion,
		Time:            cur.Time,
		IntervalSeconds: dt,
		SwapTotal:       cur.Mem.SwapTotal,
		SwapUsed:        cur.Mem.SwapUsed(),
		SwapFree:        cur.Mem.SwapFree,
		SwapCached:      cur.Mem.SwapCached,
		MemTotal:        cur.Mem.MemTotal,
		MemAvailable:    cur.Mem.MemAvailable,
		Zswap:           cur.Mem.Zswap,
		Zswapped:        cur.Mem.Zswapped,
		Devices:         cur.Swaps,
		CgroupVersion:   cur.CgroupVersion,
		PartialView:     (cur.HidePID && o.EUID != 0) || cur.Unreadable > 0,
		Group:           o.Group,
		Rows:            []Row{},
		Notes:           []string{},
	}
	if r.Devices == nil {
		r.Devices = []procfs.SwapDevice{}
	}
	if r.SwapTotal > 0 {
		r.SwapUsedPercent = float64(r.SwapUsed) / float64(r.SwapTotal) * 100
	}
	if dt > 0 {
		r.SwapInRate = float64(counterDelta(prev.VM.PswpIn, cur.VM.PswpIn)*o.PageSize) / dt
		r.SwapOutRate = float64(counterDelta(prev.VM.PswpOut, cur.VM.PswpOut)*o.PageSize) / dt
	}
	if cur.Pressure != nil {
		v := cur.Pressure.SomeAvg10
		r.PressurePercent = &v
	}

	r.Status, r.StatusReason = status(r, o)
	r.LikelyCause = likelyCause(prev, cur, o, dt)
	r.Rows = rows(prev, cur, o)

	for _, p := range cur.Procs {
		r.AttributedSwap += p.Swap
	}
	if r.AttributedSwap <= r.SwapUsed {
		r.UnattributedSwap = r.SwapUsed - r.AttributedSwap
	}

	r.Notes = notes(r, cur)
	return r
}

func counterDelta(a, b uint64) uint64 {
	if b < a { // counter reset; cannot happen without a reboot
		return 0
	}
	return b - a
}

// status follows activity as well as fill level: high usage alone is not a
// problem, sustained swap-in with memory pressure is.
func status(r Report, o Options) (string, string) {
	if r.SwapTotal == 0 {
		return StatusNone, "no swap is configured"
	}
	pct := r.SwapUsedPercent
	var crit, warn string
	switch {
	case pct >= o.CritPercent:
		crit = fmt.Sprintf("swap above %g%%", o.CritPercent)
	case pct >= o.WarnPercent:
		warn = fmt.Sprintf("swap above %g%%", o.WarnPercent)
	}
	if r.PressurePercent != nil {
		p := *r.PressurePercent
		switch {
		case p >= o.WarnPressure*3 && crit == "":
			crit = fmt.Sprintf("memory pressure %.1f%%", p)
		case p >= o.WarnPressure && warn == "" && crit == "":
			warn = fmt.Sprintf("memory pressure %.1f%%", p)
		}
	} else {
		in := r.SwapInRate
		switch {
		case in >= o.CritSwapIn && crit == "":
			crit = fmt.Sprintf("swap-in %s/s", humanRate(in))
		case in >= o.WarnSwapIn && warn == "" && crit == "":
			warn = fmt.Sprintf("swap-in %s/s", humanRate(in))
		}
	}
	switch {
	case crit != "":
		return StatusCrit, crit
	case warn != "":
		return StatusWarn, warn
	}
	return StatusOK, ""
}

func humanRate(b float64) string {
	return strconv.FormatFloat(b/mb, 'f', 1, 64) + " MB"
}

func likelyCause(prev, cur Snapshot, o Options, dt float64) *Cause {
	if dt <= 0 || counterDelta(prev.VM.PswpOut, cur.VM.PswpOut) == 0 {
		return nil
	}
	var best *Cause
	for k, p := range cur.Procs {
		if !p.HasMemory {
			continue
		}
		before := prev.Procs[k] // zero value for a process that just started
		growth := int64(p.RSS+p.Swap) - int64(before.RSS+before.Swap)
		if growth < int64(o.CauseMinGrowth) {
			continue
		}
		if best == nil || growth > best.MemoryChange || (growth == best.MemoryChange && p.PID < best.PID) {
			best = &Cause{PID: p.PID, Name: p.Name, MemoryChange: growth, Seconds: dt}
		}
	}
	return best
}

type acc struct {
	row  Row
	uids map[uint32]bool
	cg   string
}

func rows(prev, cur Snapshot, o Options) []Row {
	groups := map[string]*acc{}
	for k, p := range cur.Procs {
		if !p.HasMemory {
			continue
		}
		var key, name string
		switch o.Group {
		case GroupService:
			key, name = p.Cgroup, procfs.ServiceName(p.Cgroup)
		case GroupUser:
			key, name = "u"+strconv.FormatUint(uint64(p.UID), 10), userName(o.Users, p.UID)
		default:
			key, name = strconv.Itoa(k.PID)+"/"+strconv.FormatUint(k.Start, 10), p.Name
		}
		a := groups[key]
		if a == nil {
			a = &acc{row: Row{Name: name, ID: o.Group + ":" + key}, uids: map[uint32]bool{}, cg: p.Cgroup}
			groups[key] = a
		}
		before := prev.Procs[k]
		a.row.Processes++
		a.row.Swap += p.Swap
		a.row.RAM += p.RSS
		a.row.SwapChange += int64(p.Swap) - int64(before.Swap)
		a.row.RAMChange += int64(p.RSS) - int64(before.RSS)
		a.uids[p.UID] = true
		a.row.Members = append(a.row.Members, k)
		if o.Group == GroupProcess {
			a.row.PID = p.PID
		}
	}

	out := make([]Row, 0, len(groups))
	for _, a := range groups {
		if len(a.uids) == 1 {
			for uid := range a.uids {
				a.row.User = userName(o.Users, uid)
			}
		}
		if o.Group == GroupService {
			if cs, ok := cur.Cgroups[a.cg]; ok {
				v := cs.Current
				a.row.KernelSwap = &v
				a.row.KernelSwapPeak = cs.Peak
			}
		}
		if a.row.Swap == 0 && (a.row.KernelSwap == nil || *a.row.KernelSwap == 0) {
			continue
		}
		m := a.row.Members
		sort.Slice(m, func(i, j int) bool { return m[i].PID < m[j].PID })
		out = append(out, a.row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Swap != out[j].Swap {
			return out[i].Swap > out[j].Swap
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func userName(users map[uint32]string, uid uint32) string {
	if n, ok := users[uid]; ok {
		return n
	}
	return strconv.FormatUint(uint64(uid), 10)
}

func notes(r Report, cur Snapshot) []string {
	n := []string{}
	if r.SwapTotal == 0 {
		return append(n, "No swap is configured; RAM and memory pressure are still shown.")
	}
	if r.PartialView {
		n = append(n, "Partial view: some processes are hidden (hidepid) or unreadable. Run as root to see them all.")
	}
	if r.AttributedSwap > r.SwapUsed {
		n = append(n, "Processes add up to more than used swap: forked processes can each count the same page.")
	}
	if r.PressurePercent == nil {
		n = append(n, "Memory pressure is not available (the kernel needs psi=1), so status uses the swap-in rate.")
	}
	for _, d := range cur.Swaps {
		if d.Zram {
			n = append(n, "Swap is on zram: swapped pages are compressed RAM, not disk.")
			break
		}
	}
	return n
}
