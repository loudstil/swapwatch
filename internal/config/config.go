// Package config loads, validates and saves config.toml.
//
// The screen reads ~/.config/swapwatch/config.toml and the settings screen
// rewrites it. The recorder service reads /etc/swapwatch/config.toml. Both
// files use the same format; a missing file means the defaults.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// SystemPath is the recorder's settings file.
const SystemPath = "/etc/swapwatch/config.toml"

// UserPath is the screen's settings file: $XDG_CONFIG_HOME/swapwatch or
// ~/.config/swapwatch.
func UserPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "swapwatch", "config.toml"), nil
}

// The values a setting may take. The screen's names match these.
var (
	Themes = []string{"dark", "light", "high-contrast"}
	Sorts  = []string{"swap", "change", "ram"}
	Groups = []string{"process", "service", "user"}
)

// Config is the whole file.
type Config struct {
	Screen   Screen   `toml:"screen"`
	Status   Status   `toml:"status"`
	Recorder Recorder `toml:"recorder"`
}

// Screen is how the live screen looks and starts.
type Screen struct {
	Refresh Duration `toml:"refresh"`
	Theme   string   `toml:"theme"`
	Sort    string   `toml:"sort"`
	Group   string   `toml:"group"`
	MinSwap Size     `toml:"min_swap"` // hide smaller processes
}

// Status holds the thresholds for OK, WARN and CRIT.
type Status struct {
	WarnPercent  float64 `toml:"warn_percent"`
	CritPercent  float64 `toml:"crit_percent"`
	WarnPressure float64 `toml:"warn_pressure"` // memory pressure, 10 s average, %
}

// Recorder is the background recorder's sampling and retention.
type Recorder struct {
	Interval     Duration `toml:"interval"`
	KeepDays     int      `toml:"keep_days"`
	TopProcesses int      `toml:"top_processes"`
}

// Keep is how long the recorder keeps history.
func (r Recorder) Keep() time.Duration { return time.Duration(r.KeepDays) * 24 * time.Hour }

// Default is the blueprint's settings.
func Default() Config {
	return Config{
		Screen: Screen{
			Refresh: Duration(2 * time.Second),
			Theme:   "dark",
			Sort:    "swap",
			Group:   "process",
			MinSwap: 1 << 20,
		},
		Status: Status{WarnPercent: 50, CritPercent: 80, WarnPressure: 5},
		Recorder: Recorder{
			Interval:     Duration(10 * time.Second),
			KeepDays:     7,
			TopProcesses: 20,
		},
	}
}

// Load reads path over the defaults. A missing file gives the defaults and
// no error; anything else wrong, including a misspelt setting, is an error
// that names the file.
func Load(path string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	md, err := toml.NewDecoder(bytes.NewReader(b)).Decode(&c)
	if err != nil {
		var pe toml.ParseError
		if errors.As(err, &pe) {
			return Default(), fmt.Errorf("%s: line %d: %s", path, pe.Position.Line, pe.Message)
		}
		return Default(), fmt.Errorf("%s: %w", path, err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		return Default(), fmt.Errorf("%s: unknown setting %q", path, u[0].String())
	}
	if err := c.Validate(); err != nil {
		return Default(), fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Validate checks every value is one swapwatch can use.
func (c Config) Validate() error {
	s, st, r := c.Screen, c.Status, c.Recorder
	oneOf := func(name, v string, allowed []string) error {
		if slices.Contains(allowed, v) {
			return nil
		}
		return fmt.Errorf("%s must be %s, not %q", name, orList(allowed), v)
	}
	switch {
	case time.Duration(s.Refresh) < 100*time.Millisecond || time.Duration(s.Refresh) > time.Minute:
		return fmt.Errorf("screen.refresh must be between 100ms and 1m, not %s", s.Refresh)
	case oneOf("screen.theme", s.Theme, Themes) != nil:
		return oneOf("screen.theme", s.Theme, Themes)
	case oneOf("screen.sort", s.Sort, Sorts) != nil:
		return oneOf("screen.sort", s.Sort, Sorts)
	case oneOf("screen.group", s.Group, Groups) != nil:
		return oneOf("screen.group", s.Group, Groups)
	case s.MinSwap > 1<<40:
		return fmt.Errorf("screen.min_swap must be at most 1TB, not %s", s.MinSwap)
	case st.WarnPercent < 1 || st.WarnPercent > 99:
		return fmt.Errorf("status.warn_percent must be between 1 and 99, not %v", st.WarnPercent)
	case st.CritPercent <= st.WarnPercent || st.CritPercent > 100:
		return fmt.Errorf("status.crit_percent must be above warn_percent (%v) and at most 100, not %v", st.WarnPercent, st.CritPercent)
	case st.WarnPressure < 0.1 || st.WarnPressure > 33:
		return fmt.Errorf("status.warn_pressure must be between 0.1 and 33 (CRIT is 3 times it), not %v", st.WarnPressure)
	case time.Duration(r.Interval) < time.Second || time.Duration(r.Interval) > 10*time.Minute:
		return fmt.Errorf("recorder.interval must be between 1s and 10m, not %s", r.Interval)
	case r.KeepDays < 1 || r.KeepDays > 90:
		return fmt.Errorf("recorder.keep_days must be between 1 and 90, not %d", r.KeepDays)
	case r.TopProcesses < 1 || r.TopProcesses > 100:
		return fmt.Errorf("recorder.top_processes must be between 1 and 100, not %d", r.TopProcesses)
	}
	return nil
}

func orList(v []string) string {
	if len(v) < 2 {
		return strings.Join(v, "")
	}
	return strings.Join(v[:len(v)-1], ", ") + " or " + v[len(v)-1]
}

// Render writes c as a commented file. The recorder section is included
// only when withRecorder is set: the screen's own file does not need it.
func Render(c Config, withRecorder bool) []byte {
	var b strings.Builder
	line := func(key, value, comment string) {
		s := key + " = " + value
		if comment != "" {
			s += strings.Repeat(" ", max(1, 24-len(s))) + "# " + comment
		}
		b.WriteString(s + "\n")
	}
	q := strconv.Quote
	if withRecorder {
		b.WriteString("# swapwatch settings. The recorder reads this file when it starts:\n# after a change, run: systemctl restart swapwatch\n")
	} else {
		b.WriteString("# swapwatch screen settings. The settings screen (\",\") rewrites this file.\n# The recorder's settings are in " + SystemPath + ".\n")
	}
	b.WriteString("\n[screen]\n")
	line("refresh", q(c.Screen.Refresh.String()), "100ms to 1m")
	line("theme", q(c.Screen.Theme), orList(Themes))
	line("sort", q(c.Screen.Sort), orList(Sorts))
	line("group", q(c.Screen.Group), orList(Groups))
	line("min_swap", q(c.Screen.MinSwap.String()), "hide smaller processes")
	b.WriteString("\n[status]\n")
	line("warn_percent", number(c.Status.WarnPercent), "swap used, %")
	line("crit_percent", number(c.Status.CritPercent), "")
	line("warn_pressure", number(c.Status.WarnPressure), "memory pressure, 10 s average, %; CRIT at 3x")
	if withRecorder {
		b.WriteString("\n[recorder]\n")
		line("interval", q(c.Recorder.Interval.String()), "1s to 10m")
		line("keep_days", strconv.Itoa(c.Recorder.KeepDays), "1 to 90; a week at 10 s is about 70 MB")
		line("top_processes", strconv.Itoa(c.Recorder.TopProcesses), "swap holders stored per sample")
	}
	return []byte(b.String())
}

// number writes a float as TOML, with ".0" kept off whole percentages.
func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Save writes the screen's file at path: through a temporary file and a
// rename, so a crash never leaves half a file.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config.toml.*")
	if err != nil {
		return err
	}
	_, werr := f.Write(Render(c, false))
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return nil
}

// Duration is a time.Duration written as a string such as "2s" or "1m".
type Duration time.Duration

// UnmarshalText reads a Go duration.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(strings.TrimSpace(string(b)))
	if err != nil {
		return fmt.Errorf("%q is not a duration such as \"2s\" or \"1m\"", b)
	}
	*d = Duration(v)
	return nil
}

// MarshalText writes the duration.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// String is the shortest form: "2s", "1m", "1m30s", "500ms".
func (d Duration) String() string {
	v := time.Duration(d)
	switch {
	case v == 0:
		return "0s"
	case v%time.Hour == 0:
		return strconv.FormatInt(int64(v/time.Hour), 10) + "h"
	case v < time.Hour && v%time.Minute == 0:
		return strconv.FormatInt(int64(v/time.Minute), 10) + "m"
	}
	s := v.String() // "1.5s", "1m30s", "1h30m0s"
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	return s
}

// Size is a byte count written as "1MB", "512KB" or a plain number of
// bytes. KB, MB and GB are powers of 1024, as on the screen.
type Size uint64

var sizeUnits = []struct {
	name string
	n    uint64
}{{"TB", 1 << 40}, {"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"B", 1}}

// UnmarshalTOML takes a string ("10MB", "1.5 GB", "0") or an integer.
func (s *Size) UnmarshalTOML(v any) error {
	switch v := v.(type) {
	case int64:
		if v < 0 {
			return fmt.Errorf("size %d is negative", v)
		}
		*s = Size(v)
		return nil
	case string:
		n, err := ParseSize(v)
		*s = n
		return err
	}
	return fmt.Errorf("size must be a string such as \"1MB\", not %v", v)
}

// ParseSize reads "10MB", "1.5 GB", "512k" or "0".
func ParseSize(text string) (Size, error) {
	t := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	t = strings.Replace(t, "IB", "B", 1) // MiB is MB here
	mult := uint64(1)
	for _, u := range sizeUnits {
		if num, ok := strings.CutSuffix(t, u.name); ok {
			t, mult = num, u.n
			break
		}
		if u.name != "B" {
			if num, ok := strings.CutSuffix(t, u.name[:1]); ok {
				t, mult = num, u.n
				break
			}
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil || f < 0 || math.IsInf(f, 0) || f*float64(mult) > float64(math.MaxInt64) {
		return 0, fmt.Errorf("%q is not a size such as \"1MB\"", text)
	}
	return Size(math.Round(f * float64(mult))), nil
}

// String writes the largest unit that divides the size exactly.
func (s Size) String() string {
	if s == 0 {
		return "0"
	}
	for _, u := range sizeUnits {
		if uint64(s)%u.n == 0 {
			return strconv.FormatUint(uint64(s)/u.n, 10) + u.name
		}
	}
	return strconv.FormatUint(uint64(s), 10) + "B"
}
