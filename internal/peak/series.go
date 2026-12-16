package peak

import (
	"math"
	"time"
)

// Point is one value at one time.
type Point struct {
	T time.Time
	V float64
}

// Tiers of resolution by age. Every point keeps the maximum of what it
// replaced, and the time of that maximum, so merging never hides a peak.
// Bucket edges are aligned to the clock, so all series merge the same way.
var tiers = []struct {
	after time.Duration // points older than this...
	res   time.Duration // ...are merged into buckets this wide
}{
	{24 * time.Hour, 10 * time.Minute},
	{time.Hour, time.Minute},
}

// Keep is how long a series keeps points.
const Keep = 7 * 24 * time.Hour

// compactEvery is how many additions pass between merges.
const compactEvery = 64

// Series is a time series with peak-preserving down-sampling: raw for the
// last hour, one point per minute to a day, one per ten minutes to a week.
// At a 2 s refresh a week of history is about 4,000 points.
type Series struct {
	pts   []Point
	added int
}

// Add appends a point. Points must arrive in time order.
func (s *Series) Add(t time.Time, v float64) {
	s.pts = append(s.pts, Point{t, v})
	s.added++
	if s.added%compactEvery == 0 {
		s.compact(t)
	}
}

// Len is the number of stored points.
func (s *Series) Len() int { return len(s.pts) }

// Last is the newest point; ok is false when the series is empty.
func (s *Series) Last() (p Point, ok bool) {
	if len(s.pts) == 0 {
		return p, false
	}
	return s.pts[len(s.pts)-1], true
}

func resolution(age time.Duration) time.Duration {
	for _, t := range tiers {
		if age > t.after {
			return t.res
		}
	}
	return 0
}

// compact drops points older than Keep and merges old points into buckets.
func (s *Series) compact(now time.Time) {
	out := s.pts[:0]
	var bucket time.Time
	var res time.Duration
	for _, p := range s.pts {
		age := now.Sub(p.T)
		if age > Keep {
			continue
		}
		r := resolution(age)
		if r == 0 {
			out = append(out, p)
			res = 0
			continue
		}
		b := p.T.Truncate(r)
		if len(out) > 0 && r == res && b.Equal(bucket) {
			if last := &out[len(out)-1]; p.V > last.V {
				*last = p
			}
			continue
		}
		out = append(out, p)
		bucket, res = b, r
	}
	s.pts = out
}

// Max returns the highest point in [from, to]; ok is false if none.
func (s *Series) Max(from, to time.Time) (p Point, ok bool) {
	for _, q := range s.pts {
		if q.T.Before(from) || q.T.After(to) {
			continue
		}
		if !ok || q.V > p.V {
			p, ok = q, true
		}
	}
	return p, ok
}

// Buckets splits [from, to) into n equal slices and returns the maximum of
// each, or NaN where a slice has no point. Using the maximum means a spike
// shorter than a slice still shows.
func (s *Series) Buckets(from, to time.Time, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	span := to.Sub(from)
	if n <= 0 || span <= 0 {
		return out
	}
	for _, p := range s.pts {
		if p.T.Before(from) || !p.T.Before(to) {
			continue
		}
		i := int(int64(p.T.Sub(from)) * int64(n) / int64(span))
		if math.IsNaN(out[i]) || p.V > out[i] {
			out[i] = p.V
		}
	}
	return out
}

// Sum adds bucketed series slice by slice. A slice is NaN only when every
// input is NaN there.
func Sum(all ...[]float64) []float64 {
	if len(all) == 0 {
		return nil
	}
	out := make([]float64, len(all[0]))
	for i := range out {
		out[i] = math.NaN()
		for _, b := range all {
			if i < len(b) && !math.IsNaN(b[i]) {
				if math.IsNaN(out[i]) {
					out[i] = 0
				}
				out[i] += b[i]
			}
		}
	}
	return out
}
