package store

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
)

const mb = 1 << 20

// Local midnight, so daily grouping is predictable.
var day0 = time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local)

func meta() Meta { return Meta{Interval: 10 * time.Second, Keep: 7 * 24 * time.Hour, Host: "web-01"} }

func newWriter(t *testing.T) (*Writer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "history.db")
	w, err := Create(path, meta())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w, path
}

// sample is a recorded moment holding used MB of swap, with two holders and
// one grower.
func sample(at time.Time, used uint64) Sample {
	pr := 2.5
	return Sample{
		Time: at, SwapTotal: 8192 * mb, SwapUsed: used * mb, SwapIn: 1000, SwapOut: 2000, Pressure: &pr,
		MemTotal: 16384 * mb, MemAvailable: 4096 * mb, Unattributed: 100 * mb, Window: 60,
		Cause: &sampler.Cause{PID: 446, Name: "hog", MemoryChange: 400 * mb, Seconds: 60},
		Holders: []Proc{
			{PID: 445, Start: 1, Name: "victim", User: "app", Service: "orders.service", Swap: used * mb * 3 / 4, RAM: 10 * mb},
			{PID: 446, Start: 2, Name: "hog", User: "app", Service: "orders.service", Swap: 10 * mb, RAM: 900 * mb, RAMChange: 400 * mb},
		},
		Growers: []Proc{{PID: 446, Start: 2, Name: "hog", User: "app", Service: "orders.service", RAMChange: 400 * mb}},
	}
}

// fill writes three days, one sample a minute, with each day's peak at
// 03:10 + day minutes and 1000 + 500*day MB.
func fill(t *testing.T, w *Writer) {
	t.Helper()
	for d := 0; d < 3; d++ {
		peakAt := day0.AddDate(0, 0, d).Add(3*time.Hour + time.Duration(10+d)*time.Minute)
		for m := 0; m < 24*60; m++ {
			at := day0.AddDate(0, 0, d).Add(time.Duration(m) * time.Minute)
			used := uint64(500)
			if at.Equal(peakAt) {
				used = uint64(1000 + 500*d)
			}
			if err := w.Write(sample(at, used)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRoundTrip(t *testing.T) {
	w, path := newWriter(t)
	fill(t, w)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	info, err := r.Info()
	if err != nil {
		t.Fatal(err)
	}
	last := day0.AddDate(0, 0, 3).Add(-time.Minute)
	if info.Interval != 10*time.Second || info.Host != "web-01" || !info.First.Equal(day0) || !info.Last.Equal(last) {
		t.Errorf("info: %+v", info)
	}
	if !info.Running(last.Add(20*time.Second)) || info.Running(last.Add(time.Minute)) {
		t.Error("running means a sample within three intervals")
	}

	ref, ok, err := r.Max(last.Add(-24*time.Hour), last)
	if err != nil || !ok || ref.Used != 2000*mb || ref.Time.Hour() != 3 || ref.Time.Minute() != 12 {
		t.Errorf("24h max: %+v %v %v", ref, ok, err)
	}

	peaks, err := r.DailyPeaks(day0, last, time.Local)
	if err != nil || len(peaks) != 3 {
		t.Fatalf("daily peaks: %+v %v", peaks, err)
	}
	for i, want := range []uint64{2000, 1500, 1000} { // newest first
		if peaks[i].Used != want*mb {
			t.Errorf("day %d peak %d MB, want %d", i, peaks[i].Used/mb, want)
		}
	}

	p, err := r.Peak(peaks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Used != 2000*mb || p.Interval != 10*time.Second || p.Cause == nil || p.Cause.Name != "hog" || p.Window != 60 {
		t.Errorf("peak: %+v", p)
	}
	if len(p.Holders) != 2 || p.Holders[0].Name != "victim" || p.Holders[0].User != "app" || p.Holders[0].Swap != 1500*mb {
		t.Errorf("holders: %+v", p.Holders)
	}
	if len(p.Growers) != 1 || p.Growers[0].PID != 446 || p.Growers[0].RAMChange != 400*mb {
		t.Errorf("growers: %+v", p.Growers)
	}
}

func TestBuckets(t *testing.T) {
	w, path := newWriter(t)
	fill(t, w)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	// Day 1 split into 24 hourly buckets: the 03:00 bucket holds the peak.
	b, err := r.Buckets(day0.AddDate(0, 0, 1), day0.AddDate(0, 0, 2), 24)
	if err != nil {
		t.Fatal(err)
	}
	for h, v := range b {
		want := 500.0 * mb
		if h == 3 {
			want = 1500 * mb
		}
		if v != want {
			t.Errorf("hour %d = %v MB, want %v", h, v/mb, want/mb)
		}
	}
	empty, _ := r.Buckets(day0.AddDate(0, 0, -2), day0.AddDate(0, 0, -1), 4)
	for _, v := range empty {
		if !math.IsNaN(v) {
			t.Errorf("no data should be NaN, got %v", v)
		}
	}
}

func TestPrune(t *testing.T) {
	w, path := newWriter(t)
	fill(t, w)
	n, err := w.Prune(day0.AddDate(0, 0, 2))
	if err != nil || n != 2*24*60 {
		t.Fatalf("pruned %d, %v; want %d", n, err, 2*24*60)
	}
	var procs int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM procs`).Scan(&procs); err != nil || procs != 24*60*3 {
		t.Errorf("procs left %d, want %d: process rows must go with their samples", procs, 24*60*3)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if info, _ := r.Info(); !info.First.Equal(day0.AddDate(0, 0, 2)) {
		t.Errorf("first sample after prune: %v", info.First)
	}
}

func TestSingleWriter(t *testing.T) {
	_, path := newWriter(t)
	if _, err := Create(path, meta()); !errors.Is(err, ErrLocked) {
		t.Errorf("second writer: got %v, want ErrLocked", err)
	}
}

func TestReaderIsReadOnly(t *testing.T) {
	w, path := newWriter(t)
	if err := w.Write(sample(day0, 100)); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := r.db.Exec(`DELETE FROM samples`); err == nil {
		t.Error("the reader must not be able to write")
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "none.db")); !errors.Is(err, ErrNoHistory) {
		t.Errorf("missing file: %v", err)
	}
	_, path := newWriter(t)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(path, 0o640) }()
	if os.Geteuid() != 0 { // root reads anything
		if _, err := Open(path); !errors.Is(err, os.ErrPermission) {
			t.Errorf("unreadable file: %v", err)
		}
	}
}

func TestPermissions(t *testing.T) {
	_, path := newWriter(t)
	for p, want := range map[string]os.FileMode{path: 0o640, filepath.Dir(path): 0o750} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got&^want != 0 {
			t.Errorf("%s mode %v, want at most %v", p, got, want)
		}
	}
}

func TestNewSample(t *testing.T) {
	f := procfs.New("../../testdata/fixtures/rhel9")
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	a, err := sampler.Take(f, t0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := sampler.Take(f, t0.Add(time.Minute))
	for k, p := range b.Procs {
		if p.PID == 982 {
			p.RSS += 100 * mb
			b.Procs[k] = p
		}
	}
	o := sampler.DefaultOptions()
	o.Users, _ = f.Users()
	tick, win := sampler.Reports([]sampler.Snapshot{a, b}, o)
	s := NewSample(tick, win, b, 3, 5)
	if len(s.Holders) != 3 || s.Holders[0].Name != "java" || s.Holders[0].Service != "orders.service" || s.Holders[0].Start != 12000 {
		t.Errorf("holders: %+v", s.Holders)
	}
	if len(s.Growers) != 1 || s.Growers[0].PID != 982 || s.Growers[0].Service != "postgresql.service" {
		t.Errorf("growers: %+v", s.Growers)
	}
	if s.SwapUsed != 4194304<<10 || s.Window != 60 || s.Pressure == nil {
		t.Errorf("sample: %+v", s)
	}
}

// TestSizeEstimate writes an hour at the default 10 s interval with 20
// holders and 5 growers, and reports the size a week would take.
func TestSizeEstimate(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 360 samples")
	}
	w, path := newWriter(t)
	for i := 0; i < 360; i++ {
		s := sample(day0.Add(time.Duration(i)*10*time.Second), uint64(1000+i))
		s.Holders, s.Growers = nil, nil
		for j := 0; j < 20; j++ {
			s.Holders = append(s.Holders, Proc{PID: 1000 + j, Start: uint64(j), Name: fmt.Sprintf("worker-%d", j),
				User: "app", Service: fmt.Sprintf("svc%d.service", j%6), Swap: uint64(100-j) * mb, RAM: 300 * mb,
				SwapChange: int64(i % 7), RAMChange: int64(i % 5)})
		}
		for j := 0; j < 5; j++ {
			s.Growers = append(s.Growers, s.Holders[j])
		}
		if err := w.Write(s); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	week := float64(st.Size()) * 24 * 7 / (1 << 20)
	t.Logf("one hour: %d KB; a week at 10 s: about %.0f MB", st.Size()>>10, week)
	if week > 400 {
		t.Errorf("a week would take %.0f MB", week)
	}
}
