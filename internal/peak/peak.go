// Package peak keeps swap history in memory and tracks the highest swap use
// together with the processes behind it at that moment.
//
// The process causing a peak often holds little swap itself: the kernel
// pushes out idle processes when another grows. A peak therefore keeps the
// top RAM growers and the likely cause as well as the top swap holders.
package peak

import (
	"sort"
	"time"

	"github.com/loudstil/swapwatch/internal/sampler"
)

// How many processes a peak keeps, as the blueprint's recorder does.
const (
	TopHolders = 20
	TopGrowers = 5
)

// Peak is the highest swap use seen, and what held it.
type Peak struct {
	Time         time.Time
	Used         uint64        // swap used, bytes
	Total        uint64        // swap total at that moment
	Holders      []sampler.Row // biggest swap holders, by process
	Growers      []sampler.Row // biggest RAM growers, by process
	Cause        *sampler.Cause
	Unattributed uint64  // the shared / unattributed gap
	Window       float64 // seconds the changes and cause were measured over
	Partial      bool
	Interval     time.Duration // sampling interval: shorter spikes are missed
}

// Session tracks the peak since the screen opened.
type Session struct {
	Start time.Time
	Peak  *Peak
}

// IsNewHigh reports whether used swap beats the current peak. Callers only
// build the process report, which costs a little, when it does.
func (s *Session) IsNewHigh(used uint64) bool {
	return s.Peak == nil || used > s.Peak.Used
}

// Record saves r as the new peak. r must be grouped by process, so the
// holders are processes whatever the screen shows.
func (s *Session) Record(r sampler.Report, interval time.Duration) {
	p := &Peak{
		Time:         r.Time,
		Used:         r.SwapUsed,
		Total:        r.SwapTotal,
		Cause:        r.LikelyCause,
		Unattributed: r.UnattributedSwap,
		Window:       r.IntervalSeconds,
		Partial:      r.PartialView,
		Interval:     interval,
	}
	p.Holders = top(r.Rows, TopHolders, func(a, b sampler.Row) bool { return a.Swap > b.Swap })
	growers := make([]sampler.Row, 0, len(r.Rows))
	for _, row := range r.Rows {
		if row.RAMChange+row.SwapChange > 0 {
			growers = append(growers, row)
		}
	}
	p.Growers = top(growers, TopGrowers, func(a, b sampler.Row) bool {
		return a.RAMChange+a.SwapChange > b.RAMChange+b.SwapChange
	})
	s.Peak = p
}

func top(rows []sampler.Row, n int, less func(a, b sampler.Row) bool) []sampler.Row {
	out := append([]sampler.Row(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	if len(out) > n {
		out = out[:n]
	}
	for i := range out {
		out[i].Members = nil // identities are not needed after the moment
	}
	return out
}
