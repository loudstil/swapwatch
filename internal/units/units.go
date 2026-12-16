// Package units formats byte counts, changes and durations the same way in
// the text report and on the screen.
package units

import (
	"fmt"
	"math"
	"time"
)

// Size formats bytes in binary units, labelled KB/MB/GB as free(1) does.
func Size(b uint64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(b)/(1<<10))
	case b == 0:
		return "0"
	}
	return fmt.Sprintf("%d B", b)
}

// Change formats a signed byte change: "+40 MB", "-5 MB" or "0".
func Change(d int64) string {
	switch {
	case d == 0:
		return "0"
	case d > 0:
		return "+" + Size(uint64(d))
	}
	return "-" + Size(uint64(-d))
}

// Seconds formats a duration in seconds: "5 s" or "2.5 s".
func Seconds(s float64) string {
	if s == float64(int64(s)) {
		return fmt.Sprintf("%d s", int64(s))
	}
	return fmt.Sprintf("%.1f s", s)
}

// Window describes a measurement window for a heading: "1 min" once it
// reaches a minute (within a tick), otherwise whole seconds.
func Window(s float64) string {
	if s >= 55 {
		return "1 min"
	}
	return fmt.Sprintf("%.0f s", s)
}

// Short formats bytes for a narrow axis label: "8G", "1.5G", "512M", "0".
func Short(b float64) string {
	switch {
	case b >= 1<<30:
		v := b / (1 << 30)
		if v < 10 && math.Abs(v-math.Round(v)) >= 0.05 {
			return fmt.Sprintf("%.1fG", v)
		}
		return fmt.Sprintf("%.0fG", v)
	case b >= 1<<20:
		return fmt.Sprintf("%.0fM", b/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0fK", b/(1<<10))
	}
	return "0"
}

// Clock formats a time for a label relative to now: "15:04" on the same
// day, "Mon 15:04" within a week, else "Jan 2 15:04".
func Clock(t, now time.Time) string {
	t = t.In(now.Location())
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 7*24*time.Hour:
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 2 15:04")
}
