package ui

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
)

var update = flag.Bool("update", false, "rewrite golden files")

const mb = 1 << 20

var t0 = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func fixtureFS(name string) procfs.FS {
	return procfs.New(filepath.Join("../../testdata/fixtures", name))
}

func newModel(t *testing.T, fixture string, w, h int) Model {
	t.Helper()
	f := fixtureFS(fixture)
	o := sampler.DefaultOptions()
	o.EUID = 1000
	o.Users, _ = f.Users()
	m := New(Config{FS: f, Host: "web-01", Refresh: 2 * time.Second, Options: o, MinSwap: mb})
	return send(m, tea.WindowSizeMsg{Width: w, Height: h})
}

func take(t *testing.T, fixture string, at time.Time) sampler.Snapshot {
	t.Helper()
	s, err := sampler.Take(fixtureFS(fixture), at)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// grow makes java (2211) gain swap and RAM, and the kernel swap out, so the
// second sample has rates, changes and a likely cause.
func grow(s sampler.Snapshot, swapMB, ramMB uint64) sampler.Snapshot {
	for k, p := range s.Procs {
		if p.PID == 2211 {
			p.Swap += swapMB * mb
			p.RSS += ramMB * mb
			s.Procs[k] = p
		}
	}
	s.VM.PswpOut += swapMB * mb / 4096
	s.VM.PswpIn += 2560 // 10 MB
	return s
}

// run feeds n rhel9 samples 2 s apart starting at t0. java's swap and used swap
// rise to a peak at sample n/2, 600 MB higher, then fall back.
func run(t *testing.T, m Model, n int) Model {
	t.Helper()
	for i := 0; i < n; i++ {
		s := take(t, "rhel9", t0.Add(time.Duration(i)*2*time.Second))
		up := uint64(600 * (n/2 - abs(i-n/2)) / (n / 2))
		for k, p := range s.Procs {
			if p.PID == 2211 {
				p.Swap += up * mb
				s.Procs[k] = p
			}
		}
		s.Mem.SwapFree -= up * mb
		s.VM.PswpOut += uint64(i) * 2560
		m = send(m, sampleMsg{snap: s})
	}
	return m
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// twoSamples feeds a sample at t0 and one a minute later with java grown.
func twoSamples(t *testing.T, m Model, fixture string) Model {
	m = send(m, sampleMsg{snap: take(t, fixture, t0)})
	return send(m, sampleMsg{snap: grow(take(t, fixture, t0.Add(time.Minute)), 40, 300)})
}

func send(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		m = send(m, keyMsg(k))
	}
	return m
}

func keyMsg(k string) tea.KeyPressMsg {
	special := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown,
		"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd,
		"backspace": tea.KeyBackspace,
	}
	if c, ok := special[k]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	if k == "space" {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	if k == "ctrl+c" {
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

func screen(m Model) string { return ansi.Strip(m.View().Content) }

// runDetail executes the detail read the model asked for.
func runDetail(m Model) Model {
	if cmd := m.readDetail(); cmd != nil {
		return send(m, cmd())
	}
	return m
}

func TestGoldenScreens(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) Model
	}{
		{"main", func(t *testing.T) Model { return twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9") }},
		{"narrow", func(t *testing.T) Model { return twoSamples(t, newModel(t, "rhel9", 60, 20), "rhel9") }},
		{"short", func(t *testing.T) Model { return twoSamples(t, newModel(t, "rhel9", 100, 15), "rhel9") }},
		{"first_sample", func(t *testing.T) Model {
			return send(newModel(t, "rhel9", 100, 24), sampleMsg{snap: take(t, "rhel9", t0)})
		}},
		{"service", func(t *testing.T) Model {
			return press(twoSamples(t, newModel(t, "rhel9", 110, 28), "rhel9"), "g")
		}},
		{"user", func(t *testing.T) Model {
			return press(twoSamples(t, newModel(t, "rhel9", 100, 28), "rhel9"), "g", "g")
		}},
		{"rhel8_no_psi", func(t *testing.T) Model { return twoSamples(t, newModel(t, "rhel8", 100, 26), "rhel8") }},
		{"detail_java", func(t *testing.T) Model {
			return runDetail(press(twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9"), "enter"))
		}},
		{"detail_group", func(t *testing.T) Model {
			m := press(twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9"), "g", "down", "enter")
			return runDetail(m)
		}},
		{"filter_typing", func(t *testing.T) Model {
			return press(twoSamples(t, newModel(t, "rhel9", 100, 26), "rhel9"), "/", "p", "o", "s", "t")
		}},
		{"filter_none", func(t *testing.T) Model {
			return press(twoSamples(t, newModel(t, "rhel9", 100, 26), "rhel9"), "/", "z", "z", "enter")
		}},
		{"paused", func(t *testing.T) Model {
			return press(twoSamples(t, newModel(t, "rhel9", 100, 26), "rhel9"), "space")
		}},
		{"noswap", func(t *testing.T) Model { return twoSamples(t, newModel(t, "noswap", 100, 20), "noswap") }},
		{"hidepid", func(t *testing.T) Model { return twoSamples(t, newModel(t, "hidepid", 100, 22), "hidepid") }},
		{"zram", func(t *testing.T) Model { return twoSamples(t, newModel(t, "zram", 100, 22), "zram") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkGolden(t, c.build(t), c.name) })
	}
}

// checkGolden compares the screen, without colour codes, with
// testdata/NAME.golden, and checks it fills the terminal exactly.
func checkGolden(t *testing.T, m Model, name string) {
	t.Helper()
	got := screen(m)
	lines := strings.Split(got, "\n")
	if len(lines) != m.height {
		t.Errorf("screen has %d lines, want %d", len(lines), m.height)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > m.width {
			t.Errorf("line %d is %d wide, more than %d: %q", i+1, w, m.width, l)
		}
	}
	golden := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if got != string(want) {
		t.Errorf("screen differs from %s:\n%s", golden, got)
	}
}

func TestSelectionFollowsRow(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	m = press(m, "down") // postgres 981, second by swap
	if got := m.rows[m.sel]; got.PID != 981 {
		t.Fatalf("selected %d, want 981", got.PID)
	}
	m = press(m, "s", "s") // sort by RAM: java, postgres 981, ...
	if got := m.rows[m.sel]; got.PID != 981 {
		t.Errorf("after re-sort selected %d, want 981 still", got.PID)
	}
	// A refresh keeps the same process selected.
	m = send(m, sampleMsg{snap: take(t, "rhel9", t0.Add(62*time.Second))})
	if got := m.rows[m.sel]; got.PID != 981 {
		t.Errorf("after refresh selected %d, want 981", got.PID)
	}
}

func TestSortCycle(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	for _, want := range []string{SortChange, SortRAM, SortSwap} {
		m = press(m, "s")
		if m.sort != want {
			t.Errorf("sort = %s, want %s", m.sort, want)
		}
	}
	m = press(m, "s") // change: java grew, so it leads
	if m.rows[0].PID != 2211 {
		t.Errorf("by change, first = %d, want 2211", m.rows[0].PID)
	}
}

func TestMinSwapHidesSmallRows(t *testing.T) {
	m := twoSamples(t, newModel(t, "zram", 100, 40), "zram") // systemd holds 512 KB
	for _, r := range m.rows {
		if r.Swap < mb {
			t.Errorf("row %s holds %d bytes, below min_swap", r.Name, r.Swap)
		}
	}
	if len(m.rows) >= len(m.window.Rows) {
		t.Errorf("expected some rows hidden: %d of %d shown", len(m.rows), len(m.window.Rows))
	}
}

func TestScrollKeepsSelectionVisible(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 15), "rhel9")
	m = press(m, "end")
	n := m.listHeight()
	if m.sel != len(m.rows)-1 || m.sel < m.offset || m.sel >= m.offset+n {
		t.Errorf("sel %d, offset %d, visible %d, rows %d", m.sel, m.offset, n, len(m.rows))
	}
	m = press(m, "home")
	if m.sel != 0 || m.offset != 0 {
		t.Errorf("home: sel %d offset %d", m.sel, m.offset)
	}
}

func TestFilter(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	m = press(m, "/", "a", "p", "p")
	if len(m.rows) != 1 || m.rows[0].User != "app" {
		t.Errorf("filter by user: %+v", m.rows)
	}
	m = press(m, "backspace", "backspace", "backspace", "9", "8", "1", "enter")
	if len(m.rows) != 1 || m.rows[0].PID != 981 || m.filtering {
		t.Errorf("filter by pid: %+v, filtering=%v", m.rows, m.filtering)
	}
	// While typing, letters go to the filter, not to commands.
	m = press(m, "/", "q")
	if m.filter != "981q" {
		t.Errorf("filter = %q", m.filter)
	}
	m = press(m, "esc")
	if m.filter != "" || len(m.rows) < 5 {
		t.Errorf("esc should clear: %q, %d rows", m.filter, len(m.rows))
	}
}

func TestGroupCycleResetsSelection(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	m = press(m, "down", "down", "g")
	if m.group != sampler.GroupService || m.sel != 0 || m.rows[0].Name != "orders.service" {
		t.Errorf("group %s sel %d first %q", m.group, m.sel, m.rows[0].Name)
	}
	m = press(m, "g", "g")
	if m.group != sampler.GroupProcess {
		t.Errorf("group = %s after full cycle", m.group)
	}
}

func TestHistoryKeepsAboutAMinute(t *testing.T) {
	m := newModel(t, "rhel9", 100, 32)
	for i := 0; i <= 90; i += 2 {
		m = send(m, sampleMsg{snap: take(t, "rhel9", t0.Add(time.Duration(i)*time.Second))})
	}
	span := m.history[len(m.history)-1].Time.Sub(m.history[0].Time)
	if span != changeWindow {
		t.Errorf("history spans %v, want %v", span, changeWindow)
	}
	if m.tick.IntervalSeconds != 2 {
		t.Errorf("tick interval = %v, want 2", m.tick.IntervalSeconds)
	}
}

func TestLikelyCauseUsesTheWindow(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	c := m.window.LikelyCause
	if c == nil || c.PID != 2211 || c.MemoryChange != 340*mb {
		t.Fatalf("cause = %+v", c)
	}
	if !strings.Contains(screen(m), "Likely cause: java (2211), memory +340 MB in 1 min") {
		t.Error("cause line missing from the screen")
	}
}

func TestDetail(t *testing.T) {
	m := press(twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9"), "enter")
	if m.mode != modeDetail {
		t.Fatal("enter should open detail")
	}
	s := screen(m)
	if !strings.Contains(s, "reading ...") {
		t.Error("smaps not read yet: want 'reading ...'")
	}
	m = runDetail(m)
	s = screen(m)
	for _, want := range []string{"java -Xmx4g -jar /opt/orders/orders.jar", "orders.service", "With shared memory  1.9 GB", "Share of used swap  48%"} {
		if !strings.Contains(s, want) {
			t.Errorf("detail lacks %q:\n%s", want, s)
		}
	}
	// The process exits: the next sample no longer has it.
	cur := take(t, "rhel9", t0.Add(62*time.Second))
	for k := range cur.Procs {
		if k.PID == 2211 {
			delete(cur.Procs, k)
		}
	}
	m = send(m, sampleMsg{snap: cur})
	if !strings.Contains(screen(m), "This process has exited.") {
		t.Error("want exited message")
	}
	m = press(m, "esc")
	if m.mode != modeMain {
		t.Error("esc should go back")
	}
}

func TestDetailWithoutPermission(t *testing.T) {
	m := press(twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9"), "enter")
	k := m.detail.row.Members[0]
	m = send(m, detailMsg{key: k, cmdline: "java", err: errNeedsRoot})
	if !strings.Contains(screen(m), "With shared memory  needs root") {
		t.Errorf("want 'needs root':\n%s", screen(m))
	}
	// A late answer for another process is ignored.
	m = send(m, detailMsg{key: sampler.Key{PID: 1}, cmdline: "other"})
	if m.detail.cmdline != "java" {
		t.Error("stale detail answer was applied")
	}
}

func TestPauseAndQuit(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	m = press(m, "space")
	if !m.paused || !strings.Contains(screen(m), "PAUSED") {
		t.Error("space should pause")
	}
	if _, cmd := m.Update(keyMsg("q")); cmd == nil || cmd() != tea.Quit() {
		t.Error("q should quit")
	}
	if _, cmd := m.Update(keyMsg("ctrl+c")); cmd == nil || cmd() != tea.Quit() {
		t.Error("ctrl+c should quit")
	}
}

func TestSampleCommandReadsFixture(t *testing.T) {
	m := newModel(t, "rhel9", 100, 32)
	msg, ok := m.Init()().(sampleMsg)
	if !ok || msg.err != nil || len(msg.snap.Procs) == 0 {
		t.Errorf("Init sample: %+v", msg.err)
	}
}

func TestReadErrorIsShownAndKeepsData(t *testing.T) {
	m := twoSamples(t, newModel(t, "rhel9", 100, 32), "rhel9")
	m = send(m, sampleMsg{err: os.ErrPermission})
	s := screen(m)
	if !strings.Contains(s, "Read failed: permission denied") || !strings.Contains(s, "java") {
		t.Errorf("want error line and old data:\n%s", s)
	}
}

// The terminal size arrives before the first sample: nothing may assume
// samples exist yet.
func TestResizeAndKeysBeforeFirstSample(t *testing.T) {
	m := newModel(t, "rhel9", 100, 30) // sends a WindowSizeMsg
	m = press(m, "down", "end", "s", "g", "+", "-", "p", "esc", "/", "x", "enter", "enter")
	m = send(m, tea.WindowSizeMsg{Width: 50, Height: 10})
	if s := screen(m); !strings.Contains(s, "Reading /proc") {
		t.Errorf("want the loading screen:\n%s", s)
	}
}

func TestGoldenGraphScreens(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) Model
	}{
		{"graph_main", func(t *testing.T) Model { return run(t, newModel(t, "rhel9", 100, 36), 150) }},
		{"graph_zoom_15m", func(t *testing.T) Model {
			return press(run(t, newModel(t, "rhel9", 100, 36), 150), "-")
		}},
		{"graph_detail", func(t *testing.T) Model {
			return runDetail(press(run(t, newModel(t, "rhel9", 100, 40), 150), "enter"))
		}},
		{"peaks_list", func(t *testing.T) Model {
			return press(run(t, newModel(t, "rhel9", 100, 24), 150), "p")
		}},
		{"peak_open", func(t *testing.T) Model {
			return press(run(t, newModel(t, "rhel9", 100, 30), 150), "p", "enter")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkGolden(t, c.build(t), c.name) })
	}
}

func TestSessionPeakIsTheHighestSample(t *testing.T) {
	m := run(t, newModel(t, "rhel9", 100, 36), 150)
	p := m.session.Peak
	if p == nil {
		t.Fatal("no peak")
	}
	wantAt := t0.Add(75 * 2 * time.Second)
	if !p.Time.Equal(wantAt) || p.Used != 4194304<<10+600*mb {
		t.Errorf("peak %v at %v, want %v at %v", p.Used, p.Time, 4194304<<10+600*mb, wantAt)
	}
	if p.Holders[0].PID != 2211 || p.Holders[0].Swap != 1992294<<10+600*mb {
		t.Errorf("top holder at the peak: %+v", p.Holders[0])
	}
	if s := screen(m); !strings.Contains(s, "session peak 4.6 GB 10:02") || !strings.Contains(s, "peak 4.6 GB at 10:02") {
		t.Errorf("peak line or graph heading missing:\n%s", s)
	}
}

func TestZoomKeys(t *testing.T) {
	m := run(t, newModel(t, "rhel9", 100, 36), 10)
	for _, want := range []int{1, 2, 3, 4, 5, 5} {
		m = press(m, "-")
		if m.zoom != want {
			t.Errorf("zoom = %d, want %d", m.zoom, want)
		}
	}
	m = press(m, "+", "=")
	if m.zoom != 3 {
		t.Errorf("zoom = %d, want 3", m.zoom)
	}
	if !strings.Contains(screen(m), "last 6 hours") {
		t.Error("graph heading should name the span")
	}
}

func TestPeakViewsNavigation(t *testing.T) {
	m := run(t, newModel(t, "rhel9", 100, 30), 20)
	m = press(m, "p")
	if m.mode != modePeaks {
		t.Fatal("p should open the peak list")
	}
	m = press(m, "enter")
	if m.mode != modePeak || !strings.Contains(screen(m), "Biggest swap holders") {
		t.Fatal("enter should open the peak")
	}
	m = press(m, "esc")
	if m.mode != modePeaks {
		t.Error("esc from a peak returns to the list")
	}
	m = press(m, "esc")
	if m.mode != modeMain {
		t.Error("esc from the list returns to the main screen")
	}
}

func TestProcessHistoryDropsExitedProcesses(t *testing.T) {
	m := run(t, newModel(t, "rhel9", 100, 30), 3)
	if m.procs[sampler.Key{PID: 2211, Start: 12000}] == nil {
		t.Fatal("java should have a history")
	}
	if m.procs[sampler.Key{PID: 2, Start: 100}] != nil {
		t.Error("a kernel thread holding no swap should not")
	}
	s := take(t, "rhel9", t0.Add(time.Minute))
	delete(s.Procs, sampler.Key{PID: 2211, Start: 12000})
	m = send(m, sampleMsg{snap: s})
	if m.procs[sampler.Key{PID: 2211, Start: 12000}] != nil {
		t.Error("history of an exited process should be dropped")
	}
}
