// Package units formats byte counts, changes and durations the same way in
// the text report and on the screen.
package units

import "fmt"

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
