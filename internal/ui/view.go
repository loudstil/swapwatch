package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/units"
)

// Basic ANSI colours follow the terminal's own palette, so they stay
// readable on dark and light backgrounds. Themes come with the settings
// screen. Status always comes with a word, never colour alone.
var (
	stOK     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	stWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	stCrit   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	stAccent = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	stDim    = lipgloss.NewStyle().Faint(true)
	stBold   = lipgloss.NewStyle().Bold(true)
	stSel    = lipgloss.NewStyle().Reverse(true).Bold(true)
)

func statusStyle(s string) lipgloss.Style {
	switch s {
	case sampler.StatusOK:
		return stOK
	case sampler.StatusCrit:
		return stCrit
	}
	return stWarn
}

// bigChange marks a CHANGE value worth a glance, as in the prototype.
const bigChange = 50 << 20

// minListRows is the fewest rows the list keeps before optional header
// lines are dropped.
const minListRows = 5

// View renders the screen.
func (m Model) View() tea.View {
	var lines []string
	switch {
	case len(m.history) == 0 && m.err == nil:
		lines = append(m.titleBar(), "Reading /proc ...")
	case len(m.history) == 0:
		lines = m.titleBar()
	case m.tick.Status == sampler.StatusNone:
		lines = m.noSwap()
	case m.mode == modeDetail:
		lines = append(m.detailTop(), m.detailBody()...)
	case m.mode == modePeaks:
		lines = append(m.titleBar(), m.peaksBody()...)
	case m.mode == modePeak:
		lines = append(m.titleBar(), m.peakBody()...)
	default:
		lines = append(m.mainTop(), m.list()...)
	}

	foot := []string{}
	if m.err != nil {
		foot = append(foot, stCrit.Render("Read failed: "+m.err.Error()))
	}
	foot = append(foot, stDim.Render(m.keyHelp()))

	for len(lines)+len(foot) < m.height {
		lines = append(lines, "")
	}
	lines = append(lines[:max(0, min(len(lines), m.height-len(foot)))], foot...)
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "")
	}

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = "swapwatch · " + m.cfg.Host
	return v
}

func (m Model) titleBar() []string {
	state := stDim.Render("every " + m.cfg.Refresh.String())
	if m.paused {
		state = stWarn.Bold(true).Render("PAUSED")
	}
	if r := m.recorderState(); r != "" {
		state += "   " + r
	}
	return []string{
		stAccent.Bold(true).Render("swapwatch") + "   " + m.cfg.Host + "   " + state,
		stDim.Render(strings.Repeat("─", max(0, m.width))),
	}
}

// statusLines is the status block under the title: swap used, meter,
// rates and any reasons. It is always shown.
func (m Model) statusLines() []string {
	r := m.tick
	st := statusStyle(r.Status)

	lines := m.titleBar()
	left := fmt.Sprintf("%s of %s swap used", stBold.Render(units.Size(r.SwapUsed)), units.Size(r.SwapTotal))
	right := st.Bold(true).Render(fmt.Sprintf("%.0f%% %s", r.SwapUsedPercent, r.Status))
	lines = append(lines, spread(left, right, m.width), m.meter(r.SwapUsedPercent, st))

	label := stDim.Render
	if len(m.history) < 2 {
		lines = append(lines, label("in")+" -   "+label("out")+" -   "+label("measuring ..."))
	} else {
		lines = append(lines, fmt.Sprintf("%s %s/s   %s %s/s   %s %s",
			label("in"), units.Size(uint64(r.SwapInRate)),
			label("out"), units.Size(uint64(r.SwapOutRate)),
			label("pressure"), pressure(r)))
	}
	if r.StatusReason != "" {
		lines = append(lines, st.Render(r.Status+": "+r.StatusReason))
	}
	if c := m.window.LikelyCause; c != nil {
		lines = append(lines, stCrit.Render(fmt.Sprintf("Likely cause: %s (%d), memory %s in %s",
			c.Name, c.PID, units.Change(c.MemoryChange), units.Window(c.Seconds))))
	}
	if r.PartialView {
		lines = append(lines, stWarn.Render("Partial view: some processes are hidden or unreadable. Run as root to see them all."))
	}
	return lines
}

func (m Model) rule() string { return stDim.Render(strings.Repeat("─", max(0, m.width))) }

func (m Model) meter(pct float64, st lipgloss.Style) string {
	w := max(10, m.width)
	full := max(0, min(w, int(pct/100*float64(w)+0.5)))
	return st.Render(strings.Repeat("█", full)) + stDim.Render(strings.Repeat("░", w-full))
}

func pressure(r sampler.Report) string {
	if r.PressurePercent == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", *r.PressurePercent)
}

func devices(ds []procfs.SwapDevice) string {
	parts := make([]string, 0, len(ds))
	for _, d := range ds {
		kind := d.Type
		if d.Zram {
			kind = "zram, compressed RAM"
		}
		parts = append(parts, fmt.Sprintf("%s (%s) %s of %s", d.Name, kind, units.Size(d.Used), units.Size(d.Size)))
	}
	return strings.Join(parts, " · ")
}

// spread puts left and right at the two ends of a line of width w.
func spread(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	return left + strings.Repeat(" ", max(2, gap)) + right
}

// listChrome is the lines around the rows: subtitle, column header and the
// shared row.
func (m Model) listChrome() int { return 3 }

func (m Model) footLines() int {
	if m.err != nil {
		return 2
	}
	return 1
}

// listHeight is how many rows fit between the status block and the footer.
func (m Model) listHeight() int {
	l := m.layout()
	return max(1, m.height-l.topLines-m.listChrome()-m.footLines())
}

type column struct {
	title string
	width int
}

func (m Model) columns() []column {
	name := map[string]string{sampler.GroupProcess: "PROCESS", sampler.GroupService: "SERVICE", sampler.GroupUser: "USER"}[m.group]
	cols := []column{{name, 0}}
	wide := m.width >= 70
	switch m.group {
	case sampler.GroupProcess:
		cols = append(cols, column{"PID", 7})
	default:
		cols = append(cols, column{"PROCS", 6})
	}
	if wide && m.group != sampler.GroupUser {
		cols = append(cols, column{"USER", 10})
	}
	cols = append(cols, column{"SWAP", 9}, column{"CHANGE", 9}, column{"RAM", 9})
	if m.group == sampler.GroupService && m.width >= 100 {
		cols = append(cols, column{"KERNEL SWAP", 11}, column{"PEAK", 9})
	}
	fit(cols, m.width)
	return cols
}

// fit gives the first column whatever width the others leave.
func fit(cols []column, width int) {
	used := len(cols) - 1
	for _, c := range cols[1:] {
		used += c.width
	}
	cols[0].width = max(8, width-used)
}

func trimRight(s string) string { return strings.TrimRight(s, " ") }

func trunc(s string, n int) string { return ansi.Truncate(s, n, "~") }

// cells formats one line; style, when set, colours one cell by title.
func cells(cols []column, vals map[string]string, style map[string]lipgloss.Style) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		v := ansi.Truncate(vals[c.title], c.width, "~")
		pad := strings.Repeat(" ", max(0, c.width-ansi.StringWidth(v)))
		if i == 0 || c.title == "USER" {
			v += pad
		} else {
			v = pad + v
		}
		if s, ok := style[c.title]; ok {
			v = s.Render(v)
		}
		parts[i] = v
	}
	return strings.Join(parts, " ")
}

func (m Model) list() []string {
	cols := m.columns()
	sortName := map[string]string{SortSwap: "swap", SortChange: "change", SortRAM: "RAM"}[m.sort]
	over := "change over " + units.Window(m.window.IntervalSeconds)
	if m.window.IntervalSeconds == 0 {
		over = "change: measuring ..."
	}
	sub := fmt.Sprintf("by %s · sorted by %s · %s", m.group, sortName, over)
	switch {
	case m.filtering:
		sub += "   " + stBold.Render("filter: "+m.filter+"▏")
	case m.filter != "":
		sub += "   " + stBold.Render("filter: "+m.filter) + stDim.Render(" (esc clears)")
	}
	head := map[string]string{}
	for _, c := range cols {
		head[c.title] = c.title
	}
	lines := []string{stDim.Render(sub), stAccent.Render(cells(cols, head, nil))}

	n := m.listHeight()
	if len(m.rows) == 0 {
		msg := "No process holds swap."
		if m.filter != "" || len(m.window.Rows) > 0 {
			msg = "Nothing matches. Clear the filter (esc) or lower min_swap."
		}
		lines = append(lines, stWarn.Render(msg))
		n--
	}
	end := min(len(m.rows), m.offset+n)
	for i := m.offset; i < end; i++ {
		r := m.rows[i]
		vals := m.rowValues(r)
		if i == m.sel {
			lines = append(lines, stSel.Render(cells(cols, vals, nil)))
			continue
		}
		var style map[string]lipgloss.Style
		if r.SwapChange > bigChange {
			style = map[string]lipgloss.Style{"CHANGE": stWarn}
		}
		lines = append(lines, cells(cols, vals, style))
	}
	for i := end - m.offset; i < n; i++ {
		lines = append(lines, "")
	}

	label := "Shared / unattributed"
	if m.window.PartialView {
		label = "Hidden, shared, unattributed"
	}
	shared := cells(cols, map[string]string{cols[0].title: label, "SWAP": units.Size(m.window.UnattributedSwap)}, nil)
	lines = append(lines, stDim.Render(trimRight(shared)))
	return lines
}

func (m Model) rowValues(r sampler.Row) map[string]string {
	v := map[string]string{
		m.columns()[0].title: r.Name,
		"PID":                strconv.Itoa(r.PID),
		"PROCS":              strconv.Itoa(r.Processes),
		"USER":               r.User,
		"SWAP":               units.Size(r.Swap),
		"CHANGE":             units.Change(r.SwapChange),
		"RAM":                units.Size(r.RAM),
		"KERNEL SWAP":        "-",
		"PEAK":               "-",
	}
	if r.User == "" {
		v["USER"] = "-"
	}
	if r.KernelSwap != nil {
		v["KERNEL SWAP"] = units.Size(*r.KernelSwap)
	}
	if r.KernelSwapPeak != nil {
		v["PEAK"] = units.Size(*r.KernelSwapPeak)
	}
	return v
}

func (m Model) noSwap() []string {
	r := m.tick
	return append(m.titleBar(),
		stWarn.Bold(true).Render("No swap is configured on this server."),
		"",
		fmt.Sprintf("RAM %s of %s used", units.Size(r.MemTotal-min(r.MemTotal, r.MemAvailable)), units.Size(r.MemTotal)),
		"Memory pressure "+pressure(r),
		"",
		stDim.Render("swapwatch keeps checking and switches to the full screen when swap is turned on."),
	)
}

func (m Model) keyHelp() string {
	switch {
	case len(m.history) > 0 && m.tick.Status == sampler.StatusNone:
		return "q quit"
	case m.filtering:
		return "type to filter   enter done   esc clear"
	case m.mode == modeDetail:
		return "esc back   +- zoom   space " + pauseWord(m.paused) + "   q quit"
	case m.mode == modePeaks:
		return "↑↓ select   enter open   esc back   q quit"
	case m.mode == modePeak:
		return "esc back   q quit"
	}
	if m.width < 100 {
		return "↑↓ enter s sort g group / filter +- zoom p peaks q quit"
	}
	return "↑↓ select   enter details   s sort   g group   / filter   +- zoom   p peaks   space " + pauseWord(m.paused) + "   q quit"
}

func pauseWord(paused bool) string {
	if paused {
		return "resume"
	}
	return "pause"
}
