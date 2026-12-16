package ui

import (
	"errors"
	"io/fs"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/store"
)

// The screen reads the recorder's history read-only, always in commands off
// the UI loop. Results arrive as messages and are kept in histState.

// histRefresh is how often the graph and peak figures are re-read.
const histRefresh = 10 * time.Second

// histRetry is how often a missing database is looked for again, in case
// the recorder starts later.
const histRetry = 30 * time.Second

type histStatus int

const (
	histUnknown histStatus = iota // not looked yet
	histNone                      // no database: the recorder never ran here
	histDenied                    // the database exists but may not be read
	histError                     // reading failed
	histOK
)

type histKey struct {
	from, to time.Time
	n        int
}

type histState struct {
	reader  *store.Reader
	status  histStatus
	err     error
	info    store.Info
	asked   time.Time // when the last query was sent
	pending bool      // a query is running

	key     histKey   // what buckets and spanMax cover
	buckets []float64 // highest swap used per graph column, NaN without data
	spanMax *store.Ref
	day     *store.Ref // highest in the last 24 hours
	week    *store.Ref // highest in the last 7 days

	daily []store.Ref // the peak list: one per day, newest first

	peakID  int64      // the recorded peak being shown
	peak    *peak.Peak // nil while it loads
	peakErr error
}

type histMsg struct {
	reader  *store.Reader // set when this query opened the database
	status  histStatus
	err     error
	info    store.Info
	key     histKey
	buckets []float64
	spanMax *store.Ref
	day     *store.Ref
	week    *store.Ref
}

type dailyMsg struct {
	refs []store.Ref
	err  error
}

type peakLoadedMsg struct {
	id   int64
	peak *peak.Peak
	err  error
}

// on reports whether recorded history can be used.
func (h histState) on() bool { return h.status == histOK }

// running reports whether the recorder is writing right now.
func (m Model) recorderRunning() bool {
	return m.hist.on() && m.hist.info.Running(m.now())
}

// wantHistory decides whether to send a query after a sample or a change.
func (m Model) wantHistory(force bool) bool {
	if m.cfg.DB == "" || m.hist.pending || len(m.history) == 0 {
		return false
	}
	if force {
		return true
	}
	wait := histRefresh
	if !m.hist.on() {
		wait = histRetry
	}
	return m.hist.asked.IsZero() || m.now().Sub(m.hist.asked) >= wait
}

// queryHistory opens the database if needed and reads what the main screen
// shows: the graph's span, and the 24-hour and 7-day peaks.
func (m *Model) queryHistory() tea.Cmd {
	m.hist.pending = true
	m.hist.asked = m.now()
	path, r := m.cfg.DB, m.hist.reader
	from, to := m.span()
	key := histKey{from, to, m.chartColumns()}
	return func() tea.Msg {
		msg := histMsg{key: key}
		if r == nil {
			var err error
			r, err = store.Open(path)
			switch {
			case errors.Is(err, store.ErrNoHistory):
				msg.status = histNone
				return msg
			case errors.Is(err, fs.ErrPermission):
				msg.status, msg.err = histDenied, err
				return msg
			case err != nil:
				msg.status, msg.err = histError, err
				return msg
			}
			msg.reader = r
		}
		fail := func(err error) tea.Msg {
			msg.status, msg.err = histError, err
			return msg
		}
		var err error
		if msg.info, err = r.Info(); err != nil {
			return fail(err)
		}
		if msg.buckets, err = r.Buckets(from, to, key.n); err != nil {
			return fail(err)
		}
		ref := func(since time.Time) (*store.Ref, error) {
			x, ok, err := r.Max(since, to)
			if !ok || err != nil {
				return nil, err
			}
			return &x, nil
		}
		if msg.spanMax, err = ref(from); err != nil {
			return fail(err)
		}
		if msg.day, err = ref(to.Add(-24 * time.Hour)); err != nil {
			return fail(err)
		}
		if msg.week, err = ref(to.Add(-7 * 24 * time.Hour)); err != nil {
			return fail(err)
		}
		msg.status = histOK
		return msg
	}
}

func (m *Model) applyHistory(msg histMsg) tea.Cmd {
	h := &m.hist
	h.pending = false
	if msg.reader != nil {
		h.reader = msg.reader
	}
	h.status, h.err = msg.status, msg.err
	if msg.status != histOK {
		h.buckets, h.spanMax, h.day, h.week = nil, nil, nil, nil
		return nil
	}
	h.info, h.key, h.buckets, h.spanMax, h.day, h.week = msg.info, msg.key, msg.buckets, msg.spanMax, msg.day, msg.week

	// The zoom or width changed while this query ran: ask again.
	if msg.key.to.Sub(msg.key.from) != zooms[m.zoom].span || msg.key.n != m.chartColumns() {
		return m.queryHistory()
	}

	// With history to show, start at the blueprint's 24-hour view, unless
	// the user has already chosen a zoom.
	if !m.zoomChosen && !h.info.First.IsZero() && h.info.First.Before(m.session.Start) {
		m.zoomChosen = true
		m.zoom = zoom24h
		m.scroll()
		return m.queryHistory()
	}
	m.scroll()
	return nil
}

// loadDaily reads the peak list.
func (m Model) loadDaily() tea.Cmd {
	r := m.hist.reader
	if r == nil || !m.hist.on() {
		return nil
	}
	to := m.now()
	loc := to.Location()
	return func() tea.Msg {
		refs, err := r.DailyPeaks(to.Add(-7*24*time.Hour), to, loc)
		return dailyMsg{refs, err}
	}
}

// loadPeak reads one recorded peak with its processes.
func (m Model) loadPeak(id int64) tea.Cmd {
	r := m.hist.reader
	return func() tea.Msg {
		p, err := r.Peak(id)
		return peakLoadedMsg{id, p, err}
	}
}

// graphBuckets merges the session's own samples with recorded history for
// the current span. The span moves on with every sample while history is
// re-read every few seconds, so recorded columns are shifted by the time
// passed; the newest columns always have the session's own samples.
func (m Model) graphBuckets(from, to time.Time, n int) []float64 {
	own := m.used.Buckets(from, to, n)
	h := m.hist
	if !h.on() || h.key.n != n || h.key.to.Sub(h.key.from) != to.Sub(from) || len(h.buckets) != n {
		return own
	}
	step := to.Sub(from) / time.Duration(n)
	shift := int(math.Round(float64(from.Sub(h.key.from)) / float64(step)))
	out := make([]float64, n)
	for i := range out {
		a, b := own[i], math.NaN()
		if j := i + shift; j >= 0 && j < n {
			b = h.buckets[j]
		}
		switch {
		case math.IsNaN(a):
			out[i] = b
		case math.IsNaN(b):
			out[i] = a
		default:
			out[i] = math.Max(a, b)
		}
	}
	return out
}

// graphPeak is the highest point in the span from the session or history.
func (m Model) graphPeak(from, to time.Time) (peak.Point, bool) {
	p, ok := m.used.Max(from, to)
	if r := m.hist.spanMax; m.hist.on() && r != nil && !r.Time.Before(from) && !r.Time.After(to) {
		if !ok || float64(r.Used) > p.V {
			return peak.Point{T: r.Time, V: float64(r.Used)}, true
		}
	}
	return p, ok
}

// dataStart is the earliest moment with any data: the session start, or
// the first recorded sample if earlier.
func (m Model) dataStart() time.Time {
	start := m.session.Start
	if m.hist.on() && !m.hist.info.First.IsZero() && m.hist.info.First.Before(start) {
		start = m.hist.info.First
	}
	return start
}
