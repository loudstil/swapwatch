package ui

import (
	"fmt"
	"math"
	"time"

	"charm.land/lipgloss/v2"
	tslc "github.com/NimbleMarkets/ntcharts/v2/linechart/timeserieslinechart"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/store"
	"github.com/loudstil/swapwatch/internal/units"
)

// graphHeight is the chart's height, including the time axis and labels.
const graphHeight = 8

// minGraphWidth is the narrowest terminal that still gets a graph.
const minGraphWidth = 40

// The peak's column gets a background; its value and time are also written
// above the graph, so colour is never the only sign.
var stPeak = lipgloss.NewStyle().Background(lipgloss.Color("5"))

// layout decides which optional parts of the main screen fit. The graph is
// dropped first on a short terminal, then the devices line; the list keeps
// at least minListRows rows.
type layout struct {
	graph, devices bool
	topLines       int // lines above the list
}

func (m Model) layout() layout {
	l := layout{topLines: len(m.statusLines()) + 3} // rule, peak line, rule
	if len(m.history) == 0 {
		return l // nothing to draw yet; the window size can arrive first
	}
	avail := m.height - l.topLines - m.listChrome() - m.footLines()
	if devices(m.tick.Devices) != "" && avail-1 >= minListRows {
		l.devices = true
		avail--
		l.topLines++
	}
	if g := m.graphLines(m.dataStart()); m.width >= minGraphWidth && avail-g >= minListRows {
		l.graph = true
		l.topLines += g
	}
	return l
}

// graphLines is the height of a graph block: heading, chart, and a note
// when the span reaches back before start, the earliest data.
func (m Model) graphLines(start time.Time) int {
	n := 1 + graphHeight
	if from, _ := m.span(); from.Before(start) {
		n++
	}
	return n
}

func (m Model) now() time.Time { return m.history[len(m.history)-1].Time }

func (m Model) span() (from, to time.Time) {
	to = m.now()
	return to.Add(-zooms[m.zoom].span), to
}

// mainTop is everything above the process list.
func (m Model) mainTop() []string {
	l := m.layout()
	lines := m.statusLines()
	if l.devices {
		lines = append(lines, stDim.Render(devices(m.tick.Devices)))
	}
	lines = append(lines, m.rule(), m.peakLine())
	if l.graph {
		from, to := m.span()
		buckets := m.graphBuckets(from, to, m.chartColumns())
		pk, ok := m.graphPeak(from, to)
		why := ": the recorder is not running."
		if m.hist.on() {
			why = "."
		}
		lines = append(lines, m.graphBlock("Swap used", buckets, float64(m.tick.SwapTotal), pk, ok, m.dataStart(), why)...)
	}
	return append(lines, m.rule())
}

// detailTop is the status block above a row's details.
func (m Model) detailTop() []string {
	return append(m.statusLines(), m.rule())
}

// peakLine shows the session peak, and the 24-hour and 7-day peaks from
// the recorder's history, which include the session's own samples.
func (m Model) peakLine() string {
	label := stDim.Render
	now := m.now()
	s := label("session peak") + " "
	if p := m.session.Peak; p != nil {
		s += units.Size(p.Used) + " " + units.Clock(p.Time, now)
	} else {
		s += "-"
	}
	if !m.hist.on() {
		if m.width < 80 {
			return s + "   " + label("24h, 7d") + " need recorder"
		}
		return s + "   " + label("24h") + " needs recorder   " + label("7d") + " needs recorder"
	}
	show := func(r *store.Ref, since time.Duration) string {
		used, at := uint64(0), time.Time{}
		if r != nil {
			used, at = r.Used, r.Time
		}
		if p := m.session.Peak; p != nil && p.Used > used && now.Sub(p.Time) <= since {
			used, at = p.Used, p.Time
		}
		if at.IsZero() {
			return "-"
		}
		return units.Size(used) + " " + units.Clock(at, now)
	}
	return s + "   " + label("24h") + " " + show(m.hist.day, 24*time.Hour) +
		"   " + label("7d") + " " + show(m.hist.week, 7*24*time.Hour)
}

// recorderState is the title bar's word on the history database.
func (m Model) recorderState() string {
	if m.cfg.DB == "" || len(m.history) == 0 {
		return ""
	}
	switch m.hist.status {
	case histUnknown:
		return ""
	case histDenied:
		return stWarn.Render("history: no access")
	case histError:
		return stWarn.Render("history: unreadable")
	case histNone:
		return stWarn.Render("recorder off")
	}
	if m.recorderRunning() {
		return stOK.Render("recorder on")
	}
	return stWarn.Render("recorder stopped " + units.Clock(m.hist.info.Last, m.now()))
}

// chartColumns is how many buckets to draw: braille has two dots per cell.
func (m Model) chartColumns() int { return max(1, (m.width-5)*2) }

// graphBlock is a heading with the span and peak, the chart, and a note
// when there is no data for part of the span.
func (m Model) graphBlock(title string, buckets []float64, yMax float64, pk peak.Point, ok bool, start time.Time, why string) []string {
	from, to := m.span()
	right := "no data yet"
	if ok {
		right = "peak " + units.Size(uint64(pk.V)) + " at " + units.Clock(pk.T, to)
	}
	lines := []string{spread(stAccent.Render(title+", last "+zooms[m.zoom].label), right, m.width)}
	at := time.Time{}
	if ok {
		at = pk.T
	}
	lines = append(lines, splitLines(m.chart(buckets, from, to, yMax, at))...)
	if from.Before(start) {
		lines = append(lines, stDim.Render("No data before "+units.Clock(start, to)+why))
	}
	return lines
}

// chart draws bucket maxima as a braille line from 0 to yMax.
func (m Model) chart(buckets []float64, from, to time.Time, yMax float64, peakAt time.Time) string {
	loc := to.Location()
	long := to.Sub(from) > 24*time.Hour
	xLabel := func(_ int, v float64) string {
		t := time.UnixMilli(int64(math.Round(v * 1e3))).In(loc)
		if long {
			return t.Format("Mon 15:04")
		}
		return t.Format("15:04")
	}
	yMax = math.Max(yMax, 1<<20)
	c := tslc.New(m.width, graphHeight,
		tslc.WithTimeRange(from, to),
		tslc.WithYRange(0, yMax),
		tslc.WithXLabelFormatter(xLabel),
		tslc.WithYLabelFormatter(func(_ int, v float64) string { return units.Short(v) }),
		tslc.WithStyle(stAccent),
		tslc.WithAxesStyles(stDim, stDim),
	)
	if len(buckets) > 0 {
		step := to.Sub(from) / time.Duration(len(buckets))
		for i, v := range buckets {
			if !math.IsNaN(v) {
				c.Push(tslc.TimePoint{Time: from.Add(step*time.Duration(i) + step/2), Value: math.Min(v, yMax)})
			}
		}
	}
	c.DrawBraille()
	if !peakAt.IsZero() {
		c.SetColumnBackgroundStyle(peakAt, stPeak)
	}
	return c.View()
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// percentOf formats part as a share of whole: "51%".
func percentOf(part, whole uint64) string {
	if whole == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", float64(part)/float64(whole)*100)
}
