package peak

import (
	"math"
	"testing"
	"time"

	"github.com/loudstil/swapwatch/internal/sampler"
)

var t0 = time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

func TestSeriesKeepsRawForAnHour(t *testing.T) {
	var s Series
	for i := 0; i < 1800; i++ { // one hour at 2 s
		s.Add(t0.Add(time.Duration(i)*2*time.Second), float64(i))
	}
	if s.Len() != 1800 {
		t.Errorf("len = %d, want all 1800 points within the hour", s.Len())
	}
}

func TestSeriesCompactsAndKeepsPeaks(t *testing.T) {
	var s Series
	week := int(Keep / (2 * time.Second))
	spike := t0.Add(30*time.Hour + 38*time.Second) // a lone 2 s spike, almost 6 days before the end
	for i := 0; i <= week+3600; i++ {              // a week plus two hours, every 2 s
		at := t0.Add(time.Duration(i) * 2 * time.Second)
		v := 100.0
		if at.Equal(spike) {
			v = 9000
		}
		s.Add(at, v)
	}
	if n := s.Len(); n > 4500 {
		t.Errorf("a week at 2 s kept %d points, want about 4,000", n)
	}
	last, _ := s.Last()
	if first := s.pts[0].T; last.T.Sub(first) > Keep {
		t.Errorf("kept %v of history, want at most %v", last.T.Sub(first), Keep)
	}
	p, ok := s.Max(spike.Add(-time.Hour), spike.Add(time.Hour))
	if !ok || p.V != 9000 || !p.T.Equal(spike) {
		t.Errorf("spike after compaction: %+v %v, want 9000 at %v", p, ok, spike)
	}
}

func TestBuckets(t *testing.T) {
	var s Series
	for i := 0; i < 10; i++ {
		s.Add(t0.Add(time.Duration(i)*time.Second), float64(i%3))
	}
	s.Add(t0.Add(4500*time.Millisecond), 50) // a spike inside bucket 2
	b := s.Buckets(t0, t0.Add(10*time.Second), 5)
	want := []float64{1, 2, 50, 1, 2}
	for i := range want {
		if b[i] != want[i] {
			t.Errorf("bucket %d = %v, want %v", i, b[i], want[i])
		}
	}
	empty := s.Buckets(t0.Add(-time.Hour), t0.Add(-30*time.Minute), 3)
	for _, v := range empty {
		if !math.IsNaN(v) {
			t.Errorf("no data should be NaN, got %v", v)
		}
	}
}

func TestSum(t *testing.T) {
	nan := math.NaN()
	got := Sum([]float64{1, nan, nan}, []float64{2, 3, nan})
	if got[0] != 3 || got[1] != 3 || !math.IsNaN(got[2]) {
		t.Errorf("got %v", got)
	}
}

func TestSessionRecord(t *testing.T) {
	var s Session
	if !s.IsNewHigh(1) {
		t.Fatal("first value is always a new high")
	}
	mb := uint64(1 << 20)
	r := sampler.Report{
		Time: t0, SwapUsed: 400 * mb, SwapTotal: 1024 * mb, IntervalSeconds: 60,
		LikelyCause: &sampler.Cause{PID: 446, Name: "hog"},
		Rows: []sampler.Row{
			{Name: "victim", PID: 445, Swap: 355 * mb, RAMChange: -300 * int64(mb), Members: []sampler.Key{{PID: 445}}},
			{Name: "hog", PID: 446, Swap: 11 * mb, RAMChange: 416 * int64(mb), SwapChange: 11 * int64(mb)},
			{Name: "idle", PID: 1, Swap: 1 * mb},
		},
	}
	s.Record(r, 2*time.Second)
	p := s.Peak
	if p.Used != 400*mb || !p.Time.Equal(t0) || p.Cause.PID != 446 || p.Interval != 2*time.Second {
		t.Errorf("peak: %+v", p)
	}
	if len(p.Holders) != 3 || p.Holders[0].PID != 445 || p.Holders[0].Members != nil {
		t.Errorf("holders: %+v", p.Holders)
	}
	if len(p.Growers) != 1 || p.Growers[0].PID != 446 {
		t.Errorf("growers should hold only the hog: %+v", p.Growers)
	}
	if s.IsNewHigh(400*mb) || !s.IsNewHigh(401*mb) {
		t.Error("only a strictly higher value is a new peak")
	}
}
