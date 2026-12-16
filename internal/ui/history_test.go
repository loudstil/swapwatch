package ui

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/store"
)

// drive runs a command and every command its message leads to, as the
// Bubble Tea runtime would.
func drive(m Model, cmd tea.Cmd) Model {
	for cmd != nil {
		next, c := m.Update(cmd())
		m, cmd = next.(Model), c
	}
	return m
}

func queryNow(m Model) Model { return drive(m, m.queryHistory()) }

// writeHistory records the three days before t0 (from Sunday 10:00), every
// 10 minutes at 4.0 GB, with a peak at 03:10 on Monday (5.5 GB), Tuesday
// (5.0 GB) and today (4.5 GB). From t0 to last it records every 10 s, as a
// running recorder would.
func writeHistory(t *testing.T, last time.Time) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.db")
	w, err := store.Create(path, store.Meta{Interval: 10 * time.Second, Keep: 7 * 24 * time.Hour, Host: "web-01"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	write := func(at time.Time, usedMB uint64) {
		s := store.Sample{Time: at, SwapTotal: 8589930496, SwapUsed: usedMB * mb, Window: 60,
			Holders: []store.Proc{
				{PID: 2211, Name: "java", User: "app", Service: "orders.service", Swap: (usedMB - 2000) * mb, RAM: 3300 * mb},
				{PID: 981, Name: "postgres", User: "postgres", Service: "postgresql.service", Swap: 800 * mb, RAM: 1100 * mb},
			},
			Growers: []store.Proc{{PID: 4410, Name: "report-worker", User: "app", RAMChange: 900 * mb}},
			Cause:   &sampler.Cause{PID: 4410, Name: "report-worker", MemoryChange: 900 * mb, Seconds: 60},
		}
		if err := w.Write(s); err != nil {
			t.Fatal(err)
		}
	}
	for at := t0.Add(-72 * time.Hour); at.Before(t0); at = at.Add(10 * time.Minute) {
		used := uint64(4096)
		if at.Hour() == 3 && at.Minute() == 10 {
			used = uint64(6144 - 512*(3-int(t0.Sub(at).Hours()/24)))
		}
		write(at, used)
	}
	for at := t0; !at.After(last); at = at.Add(10 * time.Second) {
		write(at, 4096)
	}
	return path
}

func historyModel(t *testing.T, db string, h int) Model {
	t.Helper()
	m := newModel(t, "rhel9", 100, h)
	m.cfg.DB = db
	return m
}

func TestHistoryOn(t *testing.T) {
	db := writeHistory(t, t0.Add(5*time.Minute))
	m := run(t, historyModel(t, db, 36), 150) // samples t0 .. t0+298s
	m = queryNow(m)
	if !m.hist.on() || m.zoom != zoom24h {
		t.Fatalf("status %v, zoom %d: want history on and the 24-hour view", m.hist.status, m.zoom)
	}
	s := screen(m)
	// The session's 4.6 GB at 10:02 beats today's recorded 4.5 GB.
	for _, want := range []string{"recorder on", "24h 4.6 GB 10:02", "7d 5.5 GB Mon 03:10", "Swap used, last 24 hours", "peak 4.6 GB at 10:02"} {
		if !strings.Contains(s, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
	checkGolden(t, m, "history_main")
}

func TestHistoryPeaks(t *testing.T) {
	db := writeHistory(t, t0.Add(5*time.Minute))
	m := queryNow(run(t, historyModel(t, db, 30), 150))
	m = drive(m, func() tea.Msg { return keyMsg("p") }) // opens the list and loads daily peaks
	list := m.peakList()
	if len(list) != 5 || !list[0].session || list[1].label != "Today, 03:10" || list[3].used != 5632*mb || list[4].label != "Sun 10:00" {
		t.Fatalf("peak list: %+v", list)
	}
	checkGolden(t, m, "history_peaks")

	m = press(m, "down", "down", "down") // Monday: 5.5 GB
	m = drive(m, func() tea.Msg { return keyMsg("enter") })
	if m.mode != modePeak || m.hist.peak == nil {
		t.Fatalf("mode %v, peak %v", m.mode, m.hist.peak)
	}
	s := screen(m)
	for _, want := range []string{"Peak 5.5 GB of 8.0 GB (69%)", "Likely cause: report-worker (4410), memory +900 MB", "Sampled every 10s", "java", "report-worker"} {
		if !strings.Contains(s, want) {
			t.Errorf("peak screen lacks %q:\n%s", want, s)
		}
	}
	checkGolden(t, m, "history_peak_open")
}

func TestHistoryGraphShiftsWithTime(t *testing.T) {
	db := writeHistory(t, t0.Add(5*time.Minute))
	m := queryNow(run(t, historyModel(t, db, 36), 150))
	f0, t1 := m.span()
	before := m.graphBuckets(f0, t1, m.chartColumns())
	// Ten more seconds without a new query: the recorded part must move
	// with the span, not disappear.
	m = send(m, sampleMsg{snap: take(t, "rhel9", t0.Add(300*time.Second))})
	from, to := m.span()
	after := m.graphBuckets(from, to, m.chartColumns())
	have := func(b []float64) (n int) {
		for _, v := range b {
			if !math.IsNaN(v) {
				n++
			}
		}
		return n
	}
	if have(after) < have(before)-2 {
		t.Errorf("recorded columns went from %d to %d after a sample", have(before), have(after))
	}
}

func TestHistoryMissing(t *testing.T) {
	m := queryNow(run(t, historyModel(t, filepath.Join(t.TempDir(), "none.db"), 36), 5))
	if m.hist.status != histNone || !strings.Contains(screen(m), "recorder off") {
		t.Errorf("status %v:\n%s", m.hist.status, screen(m))
	}
	if !strings.Contains(screen(m), "24h needs recorder") {
		t.Error("peak line should say the recorder is needed")
	}
}

func TestHistoryStopped(t *testing.T) {
	db := writeHistory(t, t0.Add(-time.Hour)) // last sample before the session
	m := queryNow(run(t, historyModel(t, db, 36), 5))
	if s := screen(m); !strings.Contains(s, "recorder stopped") {
		t.Errorf("want 'recorder stopped':\n%s", s)
	}
}

func TestHistoryDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	db := writeHistory(t, t0)
	if err := os.Chmod(db, 0o000); err != nil {
		t.Fatal(err)
	}
	m := queryNow(run(t, historyModel(t, db, 36), 5))
	if m.hist.status != histDenied || !strings.Contains(screen(m), "history: no access") {
		t.Errorf("status %v:\n%s", m.hist.status, screen(m))
	}
	m = press(m, "p")
	if !strings.Contains(screen(m), "Join the swapwatch group") {
		t.Error("the peak list should say how to get access")
	}
}

func TestChosenZoomIsKept(t *testing.T) {
	db := writeHistory(t, t0.Add(5*time.Minute))
	m := run(t, historyModel(t, db, 36), 150)
	next, _ := m.Update(keyMsg("-")) // the user picks 15 min before history arrives
	m = queryNow(next.(Model))
	if m.zoom != 1 {
		t.Errorf("zoom = %d, want the user's 15 min (1)", m.zoom)
	}
}

func TestNoDatabaseConfigured(t *testing.T) {
	m := run(t, newModel(t, "rhel9", 100, 36), 5)
	if m.wantHistory(true) {
		t.Error("no DB configured: no queries")
	}
	if strings.Contains(screen(m), "recorder") && !strings.Contains(screen(m), "needs recorder") {
		t.Error("no recorder marker without a DB")
	}
}
