// Package ui is the live terminal screen. It answers, top to bottom: how bad
// is swap now, and who holds it. Samples are read in the background, so a
// slow /proc never blocks the keyboard.
package ui

import (
	"errors"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
)

// Config is what the screen needs from the command line.
type Config struct {
	FS      procfs.FS
	Host    string
	Refresh time.Duration
	// Options carries thresholds, users, euid, page size and the starting group.
	Options sampler.Options
	// MinSwap hides rows holding less swap than this many bytes.
	MinSwap uint64
	Now     func() time.Time
}

// Sort orders, cycled with "s".
const (
	SortSwap   = "swap"
	SortChange = "change"
	SortRAM    = "ram"
)

var (
	sorts  = []string{SortSwap, SortChange, SortRAM}
	groups = []string{sampler.GroupProcess, sampler.GroupService, sampler.GroupUser}
)

// changeWindow is how far back the CHANGE column and the likely cause look.
const changeWindow = time.Minute

// zooms are the graph spans, cycled with + and -.
var zooms = []struct {
	label string
	span  time.Duration
}{
	{"5 min", 5 * time.Minute},
	{"15 min", 15 * time.Minute},
	{"1 hour", time.Hour},
	{"6 hours", 6 * time.Hour},
	{"24 hours", 24 * time.Hour},
	{"7 days", 7 * 24 * time.Hour},
}

type mode int

const (
	modeMain   mode = iota
	modeDetail      // one row: Enter
	modePeaks       // peak list: p
	modePeak        // one peak: Enter in the list
)

// Messages.
type (
	sampleMsg struct {
		snap sampler.Snapshot
		err  error
	}
	tickMsg   struct{}
	detailMsg struct {
		key     sampler.Key
		cmdline string
		smaps   *procfs.SmapsRollup
		err     error // from smaps_rollup
	}
)

// Model is the Bubble Tea model for the screen.
type Model struct {
	cfg Config

	width, height int

	history []sampler.Snapshot // oldest first, about changeWindow long
	tick    sampler.Report     // previous sample vs latest: status and rates
	window  sampler.Report     // oldest vs latest: rows and likely cause
	rows    []sampler.Row      // window.Rows after min swap, filter and sort
	err     error              // last sampling error, shown until a sample works

	group, sort string
	filter      string
	filtering   bool // typing into the filter
	paused      bool

	sel    int    // index into rows
	selID  string // Row.ID of the selection, kept across refreshes
	offset int    // first visible row

	mode   mode
	detail detailState

	// History for the graphs, kept for the whole session. Pointers, so the
	// copies Bubble Tea makes of the model share them.
	used    *peak.Series                 // swap used
	procs   map[sampler.Key]*peak.Series // swap per process holding at least MinSwap
	session *peak.Session
	zoom    int // index into zooms
	peakSel int // selection in the peak list
}

type detailState struct {
	row     sampler.Row // as it was when opened; members identify the processes
	cmdline string
	smaps   *procfs.SmapsRollup
	err     error
}

// New returns a screen model. Call Run to show it.
func New(cfg Config) Model {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	g := cfg.Options.Group
	if g == "" {
		g = sampler.GroupProcess
	}
	return Model{
		cfg: cfg, group: g, sort: SortSwap, width: 100, height: 30,
		used:    &peak.Series{},
		procs:   map[sampler.Key]*peak.Series{},
		session: &peak.Session{},
	}
}

// Run shows the screen until the user quits.
func Run(cfg Config) error {
	_, err := tea.NewProgram(New(cfg)).Run()
	return err
}

// Init takes the first sample at once.
func (m Model) Init() tea.Cmd { return m.sample() }

func (m Model) sample() tea.Cmd {
	f, now := m.cfg.FS, m.cfg.Now
	return func() tea.Msg {
		s, err := sampler.Take(f, now())
		return sampleMsg{s, err}
	}
}

func (m Model) next() tea.Cmd {
	return tea.Tick(m.cfg.Refresh, func(time.Time) tea.Msg { return tickMsg{} })
}

// Update handles one message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()
		return m, nil

	case tickMsg:
		if m.paused {
			return m, m.next()
		}
		return m, m.sample()

	case sampleMsg:
		m.err = msg.err
		if msg.err == nil {
			m.add(msg.snap)
			m.record(msg.snap)
			m.rebuild()
		}
		cmds := []tea.Cmd{m.next()}
		if m.mode == modeDetail {
			cmds = append(cmds, m.readDetail())
		}
		return m, tea.Batch(cmds...)

	case detailMsg:
		if m.mode == modeDetail && len(m.detail.row.Members) == 1 && m.detail.row.Members[0] == msg.key {
			m.detail.cmdline, m.detail.smaps, m.detail.err = msg.cmdline, msg.smaps, msg.err
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// add appends a snapshot and drops those older than the change window,
// keeping one sample at or beyond it so the window spans a full minute.
func (m *Model) add(s sampler.Snapshot) {
	m.history = append(m.history, s)
	cut := s.Time.Add(-changeWindow)
	i := 0
	for i+1 < len(m.history) && !m.history[i+1].Time.After(cut) {
		i++
	}
	m.history = m.history[i:]
}

// record adds a sample to the graph history and, on a new high, saves the
// peak with the processes behind it.
func (m *Model) record(s sampler.Snapshot) {
	if m.session.Start.IsZero() {
		m.session.Start = s.Time
	}
	used := s.Mem.SwapUsed()
	m.used.Add(s.Time, float64(used))
	for k, p := range s.Procs {
		ser := m.procs[k]
		if ser == nil && p.Swap >= m.cfg.MinSwap && p.Swap > 0 {
			ser = &peak.Series{}
			m.procs[k] = ser
		}
		if ser != nil {
			ser.Add(s.Time, float64(p.Swap))
		}
	}
	for k := range m.procs {
		if _, alive := s.Procs[k]; !alive {
			delete(m.procs, k)
		}
	}

	if s.Mem.SwapTotal > 0 && m.session.IsNewHigh(used) {
		o := m.cfg.Options
		o.Group = sampler.GroupProcess
		m.session.Record(sampler.Build(m.history[0], s, o), m.cfg.Refresh)
	}
}

func (m *Model) rebuild() {
	if len(m.history) == 0 {
		return
	}
	o := m.cfg.Options
	o.Group = m.group
	cur := m.history[len(m.history)-1]
	prev := cur
	if len(m.history) > 1 {
		prev = m.history[len(m.history)-2]
	}
	m.tick = sampler.Build(prev, cur, o)
	m.window = sampler.Build(m.history[0], cur, o)
	m.applyView()
}

// applyView filters and sorts rows, then restores the selection.
func (m *Model) applyView() {
	q := strings.ToLower(strings.TrimSpace(m.filter))
	m.rows = make([]sampler.Row, 0, len(m.window.Rows))
	for _, r := range m.window.Rows {
		if r.Swap < m.cfg.MinSwap {
			continue
		}
		if q != "" && !matches(r, q) {
			continue
		}
		m.rows = append(m.rows, r)
	}
	key := func(r sampler.Row) int64 {
		switch m.sort {
		case SortChange:
			return r.SwapChange
		case SortRAM:
			return int64(r.RAM)
		}
		return int64(r.Swap)
	}
	sort.SliceStable(m.rows, func(i, j int) bool {
		a, b := m.rows[i], m.rows[j]
		if key(a) != key(b) {
			return key(a) > key(b)
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})

	m.sel = min(m.sel, len(m.rows)-1)
	for i, r := range m.rows {
		if r.ID == m.selID {
			m.sel = i
			break
		}
	}
	m.sel = max(m.sel, 0)
	m.remember()
	m.scroll()
}

func matches(r sampler.Row, q string) bool {
	if strings.Contains(strings.ToLower(r.Name), q) || strings.Contains(strings.ToLower(r.User), q) {
		return true
	}
	for _, k := range r.Members {
		if strconv.Itoa(k.PID) == q {
			return true
		}
	}
	return false
}

func (m *Model) remember() {
	if m.sel < len(m.rows) {
		m.selID = m.rows[m.sel].ID
	}
}

// scroll keeps the selection inside the visible part of the list.
func (m *Model) scroll() {
	n := m.listHeight()
	if m.sel < m.offset {
		m.offset = m.sel
	}
	if m.sel >= m.offset+n {
		m.offset = m.sel - n + 1
	}
	m.offset = max(0, min(m.offset, len(m.rows)-n))
}

func (m Model) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if s == "ctrl+c" {
		return m, tea.Quit
	}

	if m.filtering {
		switch s {
		case "enter":
			m.filtering = false
		case "esc":
			m.filtering, m.filter = false, ""
		case "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		default:
			if k.Text != "" && (k.Mod == 0 || k.Mod == tea.ModShift) {
				m.filter += k.Text
			}
		}
		m.sel, m.selID = 0, ""
		m.applyView()
		return m, nil
	}

	switch s {
	case "q":
		return m, tea.Quit
	case "space":
		m.paused = !m.paused
		return m, nil
	}

	back := s == "esc" || s == "backspace" || s == "left" || s == "h"
	switch m.mode {
	case modeDetail:
		switch {
		case back:
			m.mode = modeMain
		case s == "+" || s == "=" || s == "-":
			m.zoomBy(s)
		}
		return m, nil
	case modePeaks:
		n := len(m.peakList())
		switch {
		case back:
			m.mode = modeMain
		case s == "up" || s == "k":
			m.peakSel = max(0, m.peakSel-1)
		case s == "down" || s == "j":
			m.peakSel = min(n-1, m.peakSel+1)
		case s == "enter" && n > 0:
			m.mode = modePeak
		}
		return m, nil
	case modePeak:
		if back {
			m.mode = modePeaks
		}
		return m, nil
	}

	page := max(1, m.listHeight()-1)
	switch s {
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-page)
	case "pgdown":
		m.move(page)
	case "home":
		m.move(-len(m.rows))
	case "end":
		m.move(len(m.rows))
	case "s":
		m.sort = cycle(sorts, m.sort)
		m.applyView()
	case "g":
		m.group = cycle(groups, m.group)
		m.sel, m.selID, m.offset = 0, "", 0
		m.rebuild()
	case "/":
		m.filtering = true
	case "+", "=", "-":
		m.zoomBy(s)
	case "p":
		m.mode, m.peakSel = modePeaks, 0
	case "esc":
		m.filter = ""
		m.applyView()
	case "enter":
		if m.sel < len(m.rows) {
			m.mode = modeDetail
			m.detail = detailState{row: m.rows[m.sel]}
			return m, m.readDetail()
		}
	}
	return m, nil
}

// zoomBy moves to a shorter span for "+" (or "="), a longer one for "-".
func (m *Model) zoomBy(key string) {
	if key == "-" {
		m.zoom = min(len(zooms)-1, m.zoom+1)
	} else {
		m.zoom = max(0, m.zoom-1)
	}
	m.scroll()
}

// peakList is what the peak view lists. Until the recorder exists, that is
// the session peak alone.
func (m Model) peakList() []*peak.Peak {
	if m.session.Peak == nil {
		return nil
	}
	return []*peak.Peak{m.session.Peak}
}

func (m *Model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.sel = max(0, min(len(m.rows)-1, m.sel+d))
	m.remember()
	m.scroll()
}

func cycle(list []string, cur string) string {
	for i, v := range list {
		if v == cur {
			return list[(i+1)%len(list)]
		}
	}
	return list[0]
}

// readDetail reads the command line and smaps_rollup for a single-process
// row. Groups show totals only, so nothing is read for them.
func (m Model) readDetail() tea.Cmd {
	if len(m.detail.row.Members) != 1 {
		return nil
	}
	f, k := m.cfg.FS, m.detail.row.Members[0]
	return func() tea.Msg {
		msg := detailMsg{key: k}
		msg.cmdline, _ = f.Cmdline(k.PID)
		r, err := f.SmapsRollup(k.PID)
		switch {
		case err == nil:
			msg.smaps = &r
		case errors.Is(err, fs.ErrPermission):
			msg.err = errNeedsRoot
		default:
			msg.err = err
		}
		return msg
	}
}

var errNeedsRoot = errors.New("needs root")
