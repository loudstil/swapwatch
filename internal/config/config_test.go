package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMissingFileGivesDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil || c != Default() {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestBlueprintExample(t *testing.T) {
	// The example in the blueprint, word for word.
	c, err := Load(write(t, `
[screen]
refresh = "2s"
theme = "dark"          # dark, light, high-contrast
sort = "swap"
group = "process"       # process, service, user
min_swap = "1MB"        # hide smaller processes

[status]
warn_percent = 50
crit_percent = 80
warn_pressure = 5.0     # memory pressure, 10 s average, %

[recorder]
interval = "10s"
keep_days = 7
top_processes = 20
`))
	if err != nil || c != Default() {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestPartialFileKeepsOtherDefaults(t *testing.T) {
	c, err := Load(write(t, "[screen]\ntheme = \"light\"\nmin_swap = 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Screen.Theme, want.Screen.MinSwap = "light", 0
	if c != want {
		t.Errorf("got %+v", c)
	}
}

func TestErrors(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"[screen]\ntheme = \"blue\"", `screen.theme must be dark, light or high-contrast, not "blue"`},
		{"[screen]\nthem = \"dark\"", `unknown setting "screen.them"`},
		{"[screen]\nrefresh = \"fast\"", `"fast" is not a duration`},
		{"[screen]\nrefresh = \"10ms\"", "screen.refresh must be between 100ms and 1m"},
		{"[screen]\nmin_swap = \"lots\"", `"lots" is not a size`},
		{"[screen]\nmin_swap = -1", "negative"},
		{"[screen]\nsort = \"cpu\"", "screen.sort must be swap, change or ram"},
		{"[screen]\ngroup = \"pod\"", "screen.group must be process, service or user"},
		{"[status]\ncrit_percent = 40", "crit_percent must be above warn_percent (50)"},
		{"[status]\nwarn_percent = 0", "warn_percent must be between 1 and 99"},
		{"[status]\nwarn_pressure = 50", "warn_pressure must be between 0.1 and 33"},
		{"[recorder]\ninterval = \"500ms\"", "recorder.interval must be between 1s and 10m"},
		{"[recorder]\nkeep_days = 365", "keep_days must be between 1 and 90"},
		{"[recorder]\ntop_processes = 0", "top_processes must be between 1 and 100"},
		{"[screen\n", ": line "},
	} {
		p := write(t, tt.text)
		c, err := Load(p)
		if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), p) {
			t.Errorf("%q: error %v, want %q naming the file", tt.text, err, tt.want)
		}
		if c != Default() {
			t.Errorf("%q: a bad file should give the defaults", tt.text)
		}
	}
}

func TestSizes(t *testing.T) {
	for in, want := range map[string]Size{
		"0": 0, "1MB": 1 << 20, "1 mb": 1 << 20, "10M": 10 << 20, "1.5GB": 3 << 29,
		"512KB": 512 << 10, "512k": 512 << 10, "1MiB": 1 << 20, "100": 100, "100B": 100, "1TB": 1 << 40,
	} {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "MB", "-1MB", "1XB", "1e400"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) should fail", bad)
		}
	}
	for s, want := range map[Size]string{0: "0", 1 << 20: "1MB", 10 << 20: "10MB", 3 << 29: "1536MB", 1 << 30: "1GB", 1000: "1000B", 2048: "2KB"} {
		if s.String() != want {
			t.Errorf("Size(%d) = %q, want %q", s, s.String(), want)
		}
	}
}

func TestDurations(t *testing.T) {
	for d, want := range map[time.Duration]string{
		2 * time.Second: "2s", time.Minute: "1m", 90 * time.Second: "1m30s",
		500 * time.Millisecond: "500ms", 1500 * time.Millisecond: "1.5s", time.Hour: "1h", 90 * time.Minute: "1h30m",
	} {
		if got := Duration(d).String(); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

func TestSaveRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.toml") // the folder is made
	c := Default()
	c.Screen = Screen{Refresh: Duration(1500 * time.Millisecond), Theme: "high-contrast", Sort: "ram", Group: "user", MinSwap: 10 << 20}
	c.Status = Status{WarnPercent: 60, CritPercent: 85.5, WarnPressure: 2}
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || got != c {
		t.Errorf("got %+v, %v; want %+v", got, err, c)
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	text, _ := os.ReadFile(p)
	if strings.Contains(string(text), "[recorder]") || !strings.Contains(string(text), "The recorder's settings are in /etc/swapwatch/config.toml") {
		t.Errorf("the screen's file should point to the recorder's:\n%s", text)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".config.toml.*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestSaveRefusesBadValues(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	c := Default()
	c.Screen.Theme = "blue"
	if err := Save(p, c); err == nil {
		t.Error("saved a bad theme")
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("file written")
	}
}

// TestPackagedFile checks the file the RPM installs: it loads, equals the
// defaults, and is what Render makes.
func TestPackagedFile(t *testing.T) {
	p := "../../contrib/config.toml"
	if *update {
		if err := os.WriteFile(p, Render(Default(), true), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load(p)
	if err != nil || c != Default() {
		t.Errorf("got %+v, %v", c, err)
	}
	text, _ := os.ReadFile(p)
	if string(text) != string(Render(Default(), true)) {
		t.Error("contrib/config.toml differs from Render; run go test ./internal/config -update")
	}
}
