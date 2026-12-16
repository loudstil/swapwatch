package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/loudstil/swapwatch/internal/config"
)

// settingsModel opens the settings screen with its file in a temp folder.
func settingsModel(t *testing.T) (Model, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "swapwatch", "config.toml")
	m := newModel(t, "rhel9", 100, 30)
	m.cfg.SettingsFile = path
	m = twoSamples(t, m, "rhel9")
	t.Cleanup(func() { setTheme(defaultTheme) })
	return press(m, ","), path
}

// keys sends keys and runs the commands they lead to, as the runtime would.
func keys(m Model, ks ...string) Model {
	for _, k := range ks {
		m = drive(m, func() tea.Msg { return keyMsg(k) })
	}
	return m
}

func TestSettingsScreen(t *testing.T) {
	m, _ := settingsModel(t)
	if m.mode != modeSettings {
		t.Fatal("',' should open the settings")
	}
	m.cfg.SettingsFile = "/home/dan/.config/swapwatch/config.toml" // a stable path for the golden file
	checkGolden(t, m, "settings")
	if m = press(m, "esc"); m.mode != modeMain {
		t.Error("esc should go back")
	}
}

func TestSettingsApplyAndSave(t *testing.T) {
	m, path := settingsModel(t)
	before := stOK.Render("OK")
	m = keys(m, "down", "right") // theme: dark -> light
	if m.theme != "light" || stOK.Render("OK") == before {
		t.Errorf("theme %q not applied", m.theme)
	}
	m = keys(m, "down", "right", "down", "right") // sort -> change, group -> service
	if m.sort != SortChange || m.group != "service" {
		t.Errorf("sort %q, group %q", m.sort, m.group)
	}
	m = keys(m, "down", "right", "right") // min_swap: 1MB -> 10MB -> 50MB
	if m.cfg.MinSwap != 50<<20 {
		t.Errorf("min_swap %d", m.cfg.MinSwap)
	}
	m = keys(m, "up", "up", "up", "up", "up", "left") // refresh: 2s -> 1s
	if m.cfg.Refresh != time.Second {
		t.Errorf("refresh %v", m.cfg.Refresh)
	}

	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := config.Default()
	want.Screen = config.Screen{Refresh: config.Duration(time.Second), Theme: "light", Sort: "change", Group: "service", MinSwap: 50 << 20}
	if got != want {
		t.Errorf("saved %+v\nwant  %+v", got, want)
	}
	if !strings.Contains(screen(m), "Saved to /") { // the temp path is wider than the screen
		t.Errorf("no saved note:\n%s", screen(m))
	}
}

func TestThresholdsStayInOrder(t *testing.T) {
	m, path := settingsModel(t)
	m.setSel = 5 // warn_percent: 50 -> 60 -> 70 -> (40, wrapping)
	m = keys(m, "right", "right")
	if m.cfg.Options.WarnPercent != 70 {
		t.Fatalf("warn %v", m.cfg.Options.WarnPercent)
	}
	m.setSel = 6 // crit_percent 80 -> 75 is fine; then 90 (wrapping) since nothing below 75
	m = keys(m, "left", "left")
	if m.cfg.Options.CritPercent != 90 {
		t.Errorf("crit %v, want 90", m.cfg.Options.CritPercent)
	}
	m.cfg.Options.CritPercent = 75 // a CRIT of 75 must push WARN past 70 to 40
	m.setSel = 5
	m = keys(m, "right")
	if m.cfg.Options.WarnPercent != 40 {
		t.Errorf("warn %v, want 40", m.cfg.Options.WarnPercent)
	}
	if !strings.Contains(screen(m), "WARN") {
		t.Error("status should follow the new thresholds")
	}
	if _, err := config.Load(path); err != nil {
		t.Error(err)
	}
}

func TestOffListValuesMoveToNeighbours(t *testing.T) {
	s := settings[0] // refresh
	for _, tt := range []struct {
		cur  string
		dir  int
		want string
	}{{"3s", 1, "5s"}, {"3s", -1, "2s"}, {"30s", 1, "1s"}, {"500ms", -1, "10s"}, {"2s", 1, "5s"}, {"10s", 1, "1s"}} {
		if got := s.nextValue(tt.cur, tt.dir); got != tt.want {
			t.Errorf("%s %+d: %s, want %s", tt.cur, tt.dir, got, tt.want)
		}
	}
}

func TestSaveErrorsAreShown(t *testing.T) {
	m, _ := settingsModel(t)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m.cfg.SettingsFile = filepath.Join(blocker, "config.toml") // a folder that is a file
	m = keys(m, "down", "right")
	if m.theme != "light" || m.saveErr == nil || !strings.Contains(screen(m), "Not saved:") {
		t.Errorf("theme %q, err %v", m.theme, m.saveErr)
	}
}

func TestSessionOnlySettings(t *testing.T) {
	m, _ := settingsModel(t)
	m.cfg.SettingsFile, m.cfg.SettingsNote = "", "no home folder"
	m = keys(m, "down", "right")
	if m.theme != "light" || !strings.Contains(screen(m), "Changes last for this session only: no home folder") {
		t.Errorf("theme %q:\n%s", m.theme, screen(m))
	}
}

func TestOneSaveAtATime(t *testing.T) {
	m, path := settingsModel(t)
	m.setSel = 1
	next, first := m.Update(keyMsg("right")) // light; its save is running
	m = next.(Model)
	next, second := m.Update(keyMsg("right")) // high-contrast, while saving
	m = next.(Model)
	if first == nil || second != nil || !m.saveAgain {
		t.Fatal("the second change should wait for the first save")
	}
	m = drive(m, first) // the first save ends and the newest settings are saved
	got, _ := config.Load(path)
	if got.Screen.Theme != "high-contrast" || m.saving {
		t.Errorf("saved theme %q, saving %v", got.Screen.Theme, m.saving)
	}
}

func TestRecorderSettingsShown(t *testing.T) {
	m, _ := settingsModel(t)
	m.cfg.Recorder = config.Recorder{Interval: config.Duration(30 * time.Second), KeepDays: 14, TopProcesses: 10}
	s := screen(m)
	for _, want := range []string{"interval        30s", "keep_days       14", "top_processes   10", "sudo systemctl restart swapwatch"} {
		if !strings.Contains(s, want) {
			t.Errorf("lacks %q", want)
		}
	}
	m.cfg.RecorderErr = errors.New("/etc/swapwatch/config.toml: unknown setting \"x\"")
	if !strings.Contains(screen(m), `unknown setting "x"`) {
		t.Error("recorder file error not shown")
	}
}

func TestStartingSortAndTheme(t *testing.T) {
	t.Cleanup(func() { setTheme(defaultTheme) })
	m := New(Config{FS: fixtureFS("rhel9"), Sort: SortRAM, Theme: "high-contrast", Refresh: time.Second})
	if m.sort != SortRAM || m.theme != "high-contrast" {
		t.Errorf("sort %q theme %q", m.sort, m.theme)
	}
	if m = New(Config{FS: fixtureFS("rhel9"), Theme: "plaid", Refresh: time.Second}); m.theme != "dark" {
		t.Errorf("unknown theme gave %q", m.theme)
	}
}

func TestThemesDiffer(t *testing.T) {
	t.Cleanup(func() { setTheme(defaultTheme) })
	seen := map[string]string{}
	for _, name := range config.Themes {
		if _, ok := themes[name]; !ok {
			t.Fatalf("theme %q has no palette", name)
		}
		setTheme(name)
		s := stOK.Render("OK") + stDim.Render("x")
		if other, dup := seen[s]; dup {
			t.Errorf("%s looks like %s", name, other)
		}
		seen[s] = name
	}
}
