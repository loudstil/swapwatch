package sampler

import "time"

// ChangeWindow is how far back changes and the likely cause look, on the
// screen and in the recorder alike.
const ChangeWindow = time.Minute

// AppendWindow appends s to h and drops snapshots older than span, keeping
// one at or beyond it so the window covers the whole span once it can.
func AppendWindow(h []Snapshot, s Snapshot, span time.Duration) []Snapshot {
	h = append(h, s)
	cut := s.Time.Add(-span)
	i := 0
	for i+1 < len(h) && !h[i+1].Time.After(cut) {
		i++
	}
	return h[i:]
}

// Reports builds two reports from a window of snapshots: tick compares the
// last two (status and rates), window compares the oldest with the latest
// (rows, changes and the likely cause). h must not be empty.
func Reports(h []Snapshot, o Options) (tick, window Report) {
	cur := h[len(h)-1]
	prev := cur
	if len(h) > 1 {
		prev = h[len(h)-2]
	}
	return Build(prev, cur, o), Build(h[0], cur, o)
}
