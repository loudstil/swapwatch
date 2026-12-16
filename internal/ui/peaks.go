package ui

import (
	"fmt"
	"strconv"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/units"
)

// peaksBody lists the peaks; opening one shows who held swap then.
func (m Model) peaksBody() []string {
	lines := []string{
		stAccent.Bold(true).Render("Peaks"),
		stDim.Render("Open one to see what held swap at that moment."),
		"",
	}
	list := m.peakList()
	if len(list) == 0 {
		lines = append(lines, "No peak yet.")
	}
	for i, p := range list {
		pct := float64(p.Used) / float64(max(1, p.Total)) * 100
		status := statusFor(pct, m.cfg.Options)
		line := fmt.Sprintf("%-28s %9s %5.0f%%  %s", "This session, "+units.Clock(p.Time, m.now()), units.Size(p.Used), pct, status)
		if i == m.peakSel {
			lines = append(lines, stSel.Render(line))
		} else {
			lines = append(lines, line[:len(line)-len(status)]+statusStyle(status).Render(status))
		}
	}
	return append(lines, "",
		stWarn.Render("Only this session is available: 24-hour and 7-day peaks need the recorder, which is not running."))
}

// statusFor is the fill-level status of a peak. Rates are not kept for a
// peak, so only the percentage thresholds apply.
func statusFor(pct float64, o sampler.Options) string {
	switch {
	case pct >= o.CritPercent:
		return sampler.StatusCrit
	case pct >= o.WarnPercent:
		return sampler.StatusWarn
	}
	return sampler.StatusOK
}

// peakBody shows one peak: the likely cause, the biggest swap holders and
// the biggest growers at that moment.
func (m Model) peakBody() []string {
	list := m.peakList()
	if m.peakSel >= len(list) {
		return []string{"No peak yet."}
	}
	p := list[m.peakSel]
	when := p.Time.Format("15:04:05")
	if c := units.Clock(p.Time, m.now()); len(c) > 5 {
		when = c
	}
	lines := []string{stAccent.Bold(true).Render(fmt.Sprintf("Peak %s of %s (%s) at %s",
		units.Size(p.Used), units.Size(p.Total), percentOf(p.Used, p.Total), when))}
	if c := p.Cause; c != nil {
		lines = append(lines, stCrit.Render(fmt.Sprintf("Likely cause: %s (%d), memory %s in the %s before",
			c.Name, c.PID, units.Change(c.MemoryChange), units.Window(c.Seconds))))
	} else {
		lines = append(lines, "No process grew sharply before this peak.")
	}
	lines = append(lines, stDim.Render(fmt.Sprintf("Sampled every %s: a spike shorter than that can be missed.", p.Interval)))
	if p.Partial {
		lines = append(lines, stWarn.Render("Partial view: some processes were hidden or unreadable."))
	}

	cols := []column{{"PROCESS", 0}, {"PID", 7}, {"USER", 10}, {"SWAP", 9}, {"RAM", 9}}
	if m.width < 70 {
		cols = []column{{"PROCESS", 0}, {"PID", 7}, {"SWAP", 9}, {"RAM", 9}}
	}
	fit(cols, m.width)
	head := map[string]string{}
	for _, c := range cols {
		head[c.title] = c.title
	}

	// Growers go last; holders get the room that is left.
	growers := m.growerLines(p)
	room := m.height - len(lines) - 4 - len(growers) - m.footLines() // blank, heading, header, shared
	lines = append(lines, "", stAccent.Render("Biggest swap holders"), stAccent.Render(cells(cols, head, nil)))
	shown := p.Holders
	if room < len(shown) {
		shown = shown[:max(0, room)]
	}
	for _, r := range shown {
		lines = append(lines, cells(cols, map[string]string{
			"PROCESS": r.Name, "PID": strconv.Itoa(r.PID), "USER": dash(r.User),
			"SWAP": units.Size(r.Swap), "RAM": units.Size(r.RAM),
		}, nil))
	}
	label := "Shared / unattributed"
	if p.Partial {
		label = "Hidden, shared, unattributed"
	}
	lines = append(lines, stDim.Render(trimRight(cells(cols, map[string]string{"PROCESS": label, "SWAP": units.Size(p.Unattributed)}, nil))))
	return append(lines, growers...)
}

func (m Model) growerLines(p *peak.Peak) []string {
	if len(p.Growers) == 0 {
		return nil
	}
	lines := []string{"", stAccent.Render(fmt.Sprintf("Biggest growers, RAM + swap in the %s before", units.Window(p.Window)))}
	for _, r := range p.Growers {
		lines = append(lines, fmt.Sprintf("%-24s %7d  %s", trunc(r.Name, 24), r.PID, units.Change(r.RAMChange+r.SwapChange)))
	}
	return lines
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
