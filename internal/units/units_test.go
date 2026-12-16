package units

import (
	"testing"
	"time"
)

func TestSize(t *testing.T) {
	for in, want := range map[uint64]string{0: "0", 512: "512 B", 22 << 10: "22 KB", 355 << 20: "355 MB", 1 << 30: "1.0 GB", 4398046511: "4.1 GB"} {
		if got := Size(in); got != want {
			t.Errorf("Size(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestChange(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 40 << 20: "+40 MB", -5 << 20: "-5 MB"} {
		if got := Change(in); got != want {
			t.Errorf("Change(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestSecondsAndWindow(t *testing.T) {
	if Seconds(5) != "5 s" || Seconds(2.5) != "2.5 s" {
		t.Error("Seconds")
	}
	if Window(12.4) != "12 s" || Window(58) != "1 min" || Window(61) != "1 min" {
		t.Error("Window")
	}
}

func TestShort(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 512: "0", 2048: "2K", 512 << 20: "512M", 8 << 30: "8G", 1.5 * (1 << 30): "1.5G", 12.4 * (1 << 30): "12G"} {
		if got := Short(in); got != want {
			t.Errorf("Short(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestClock(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for in, want := range map[time.Time]string{
		now.Add(-2 * time.Hour):       "08:00",
		now.Add(-26 * time.Hour):      "Tue 08:00",
		now.Add(-10 * 24 * time.Hour): "Dec 6 10:00",
	} {
		if got := Clock(in, now); got != want {
			t.Errorf("Clock(%v) = %q, want %q", in, got, want)
		}
	}
}
