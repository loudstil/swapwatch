package ui

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/units"
)

// maxPIDs limits the PID list of a group in the detail view.
const maxPIDs = 12

// detailBody shows one row: who it is, what it holds, and for a single
// process the detailed swap from smaps_rollup.
func (m Model) detailBody() []string {
	d := m.detail
	cur := m.history[len(m.history)-1]

	var alive []procfs.Process
	for _, k := range d.row.Members {
		if p, ok := cur.Procs[k]; ok {
			alive = append(alive, p)
		}
	}
	title := d.row.Name
	if len(d.row.Members) > 1 {
		title += fmt.Sprintf(" (%d processes)", len(d.row.Members))
	}
	lines := []string{stAccent.Bold(true).Render(title)}
	if len(alive) == 0 {
		what := "This process has exited."
		if len(d.row.Members) > 1 {
			what = "These processes have exited."
		}
		return append(lines, "", stWarn.Render(what))
	}

	// Prefer the current row, which has the change over the window and the
	// kernel's cgroup figures; fall back to summing live members.
	row, found := sampler.Row{}, false
	for _, r := range m.window.Rows {
		if r.ID == d.row.ID {
			row, found = r, true
		}
	}
	if !found {
		for _, p := range alive {
			row.Swap += p.Swap
			row.RAM += p.RSS
		}
	}

	kv := func(k, v string) string { return stDim.Render(fmt.Sprintf("%-20s", k)) + v }
	pids := make([]string, 0, len(alive))
	users, services := map[string]bool{}, map[string]bool{}
	for _, p := range alive {
		pids = append(pids, strconv.Itoa(p.PID))
		users[userName(m.cfg.Options.Users, p.UID)] = true
		services[procfs.ServiceName(p.Cgroup)] = true
	}
	if len(pids) > maxPIDs {
		pids = append(pids[:maxPIDs], fmt.Sprintf("and %d more", len(alive)-maxPIDs))
	}
	lines = append(lines,
		kv("PID", strings.Join(pids, ", ")),
		kv("User", joinKeys(users)),
		kv("Service", joinKeys(services)),
	)
	if len(d.row.Members) == 1 {
		cmd := d.cmdline
		if cmd == "" {
			cmd = "[" + alive[0].Name + "]"
		}
		lines = append(lines, kv("Command", cmd))
	}

	share := "-"
	if used := m.tick.SwapUsed; used > 0 {
		share = fmt.Sprintf("%.0f%%", float64(row.Swap)/float64(used)*100)
	}
	window := units.Window(m.window.IntervalSeconds)
	lines = append(lines, "",
		kv("Swap", units.Size(row.Swap)),
		kv("RAM", units.Size(row.RAM)),
		kv("Change over "+window, fmt.Sprintf("swap %s, RAM %s", units.Change(row.SwapChange), units.Change(row.RAMChange))),
		kv("Share of used swap", share),
	)
	if row.KernelSwap != nil {
		v := units.Size(*row.KernelSwap)
		if row.KernelSwapPeak != nil {
			v += ", peak " + units.Size(*row.KernelSwapPeak)
		}
		lines = append(lines, kv("Kernel cgroup swap", v))
	}

	if len(d.row.Members) == 1 {
		var with, pss string
		switch {
		case errors.Is(d.err, errNeedsRoot):
			with = stWarn.Render("needs root")
			pss = with
		case d.err != nil:
			with = stWarn.Render("unavailable: " + d.err.Error())
			pss = "-"
		case d.smaps == nil:
			with, pss = "reading ...", "reading ..."
		default:
			with, pss = units.Size(d.smaps.Swap), units.Size(d.smaps.SwapPSS)
		}
		lines = append(lines,
			kv("With shared memory", with),
			kv("Proportional swap", pss),
		)
	}
	lines = append(lines, m.detailGraph(len(lines))...)

	// The notes explain the swap figures; they give way to the graph.
	if len(d.row.Members) == 1 && m.height-len(m.detailTop())-len(lines)-m.footLines() >= 3 {
		lines = append(lines, "",
			stDim.Render("Swap is VmSwap, which leaves out shared memory. \"With shared memory\" and"),
			stDim.Render("\"Proportional swap\" come from smaps_rollup; the latter splits shared pages."))
	}
	return lines
}

// detailGraph is the row's own swap over the zoomed span, when it fits
// below the details. A group's graph adds up its members.
func (m Model) detailGraph(used int) []string {
	room := m.height - len(m.detailTop()) - used - m.footLines()
	if m.width < minGraphWidth || room < 1+m.graphLines(m.session.Start) {
		return nil
	}
	from, to := m.span()
	n := m.chartColumns()
	var all [][]float64
	for _, k := range m.detail.row.Members {
		if s := m.procs[k]; s != nil {
			all = append(all, s.Buckets(from, to, n))
		}
	}
	buckets := peak.Sum(all...)
	if buckets == nil { // no history kept for these processes yet
		buckets = make([]float64, n)
		for i := range buckets {
			buckets[i] = math.NaN()
		}
	}
	var pk peak.Point
	ok := false
	step := to.Sub(from) / time.Duration(n)
	for i, v := range buckets {
		if !math.IsNaN(v) && (!ok || v > pk.V) {
			pk, ok = peak.Point{T: from.Add(step*time.Duration(i) + step/2), V: v}, true
		}
	}
	yMax := 1.25 * pk.V
	why := ": process history starts with this screen."
	return append([]string{""}, m.graphBlock("Swap of "+m.detail.row.Name, buckets, yMax, pk, ok, m.session.Start, why)...)
}

func joinKeys(set map[string]bool) string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func userName(users map[uint32]string, uid uint32) string {
	if n, ok := users[uid]; ok {
		return n
	}
	return strconv.FormatUint(uint64(uid), 10)
}
