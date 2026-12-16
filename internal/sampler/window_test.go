package sampler

import (
	"testing"
	"time"
)

func TestAppendWindow(t *testing.T) {
	var h []Snapshot
	for i := 0; i <= 90; i += 10 {
		h = AppendWindow(h, Snapshot{Time: t0.Add(time.Duration(i) * time.Second)}, ChangeWindow)
	}
	if span := h[len(h)-1].Time.Sub(h[0].Time); span != ChangeWindow || len(h) != 7 {
		t.Errorf("window spans %v with %d snapshots, want 1m with 7", span, len(h))
	}
}

func TestReports(t *testing.T) {
	a := snap(t0, 100, 0, 0)
	b := snap(t0.Add(30*time.Second), 100, 0, 3000)
	c := snap(t0.Add(60*time.Second), 100, 0, 6000)
	tick, win := Reports([]Snapshot{a, b, c}, DefaultOptions())
	if tick.IntervalSeconds != 30 || win.IntervalSeconds != 60 {
		t.Errorf("tick %v s, window %v s", tick.IntervalSeconds, win.IntervalSeconds)
	}
	one, _ := Reports([]Snapshot{a}, DefaultOptions())
	if one.IntervalSeconds != 0 {
		t.Errorf("a single snapshot has no interval: %v", one.IntervalSeconds)
	}
}
