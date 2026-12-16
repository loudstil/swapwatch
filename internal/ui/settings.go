package ui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/loudstil/swapwatch/internal/config"
)

// The settings screen: each setting cycles through a short list of values
// with ← and →. A change applies at once and is saved to the screen's own
// settings file; flags given on the command line are not saved unless
// changed here.

type setting struct {
	name    string
	about   string
	options []string
	get     func(m *Model) string
	set     func(m *Model, v string)
	// num orders numeric values, so a value from the file that is not in
	// options still moves to its neighbour. Nil for words.
	num func(v string) float64
}

func durationNum(v string) float64 { d, _ := time.ParseDuration(v); return float64(d) }
func sizeNum(v string) float64     { s, _ := config.ParseSize(v); return float64(s) }
func percentNum(v string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	return f
}

func percent(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) + "%" }

var settings = []setting{
	{
		name: "refresh", about: "how often the screen reads /proc",
		options: []string{"1s", "2s", "5s", "10s"},
		get:     func(m *Model) string { return config.Duration(m.cfg.Refresh).String() },
		set: func(m *Model, v string) {
			d := time.Duration(durationNum(v))
			m.cfg.Refresh, m.saved.Screen.Refresh = d, config.Duration(d)
		},
		num: durationNum,
	},
	{
		name: "theme", about: "colours; status always has a word too",
		options: config.Themes,
		get:     func(m *Model) string { return m.theme },
		set: func(m *Model, v string) {
			m.theme, m.saved.Screen.Theme = v, v
			setTheme(v)
		},
	},
	{
		name: "sort", about: "the list's order at start",
		options: config.Sorts,
		get:     func(m *Model) string { return m.sort },
		set: func(m *Model, v string) {
			m.sort, m.saved.Screen.Sort = v, v
			m.applyView()
		},
	},
	{
		name: "group", about: "one row per process, service or user",
		options: config.Groups,
		get:     func(m *Model) string { return m.group },
		set: func(m *Model, v string) {
			m.group, m.saved.Screen.Group = v, v
			m.sel, m.selID, m.offset = 0, "", 0
			m.rebuild()
		},
	},
	{
		name: "min_swap", about: "hide processes holding less swap",
		options: []string{"0", "1MB", "10MB", "50MB", "100MB"},
		get:     func(m *Model) string { return config.Size(m.cfg.MinSwap).String() },
		set: func(m *Model, v string) {
			s, _ := config.ParseSize(v)
			m.cfg.MinSwap, m.saved.Screen.MinSwap = uint64(s), s
			m.rebuild()
		},
		num: sizeNum,
	},
	{
		name: "warn_percent", about: "WARN when swap is this full",
		options: []string{"40%", "50%", "60%", "70%"},
		get:     func(m *Model) string { return percent(m.cfg.Options.WarnPercent) },
		set: func(m *Model, v string) {
			m.cfg.Options.WarnPercent, m.saved.Status.WarnPercent = percentNum(v), percentNum(v)
			m.rebuild()
		},
		num: percentNum,
	},
	{
		name: "crit_percent", about: "CRIT when swap is this full",
		options: []string{"75%", "80%", "85%", "90%"},
		get:     func(m *Model) string { return percent(m.cfg.Options.CritPercent) },
		set: func(m *Model, v string) {
			m.cfg.Options.CritPercent, m.saved.Status.CritPercent = percentNum(v), percentNum(v)
			m.rebuild()
		},
		num: percentNum,
	},
	{
		name: "warn_pressure", about: "WARN at this memory pressure; CRIT at 3 times",
		options: []string{"2%", "5%", "10%", "20%"},
		get:     func(m *Model) string { return percent(m.cfg.Options.WarnPressure) },
		set: func(m *Model, v string) {
			m.cfg.Options.WarnPressure, m.saved.Status.WarnPressure = percentNum(v), percentNum(v)
			m.rebuild()
		},
		num: percentNum,
	},
}

// nextValue is the value after (dir 1) or before (dir -1) cur, wrapping.
func (s setting) nextValue(cur string, dir int) string {
	n := len(s.options)
	if i := slices.Index(s.options, cur); i >= 0 {
		return s.options[(i+dir+n)%n]
	}
	if s.num == nil {
		return s.options[0]
	}
	c := s.num(cur)
	if dir > 0 {
		for _, o := range s.options {
			if s.num(o) > c {
				return o
			}
		}
		return s.options[0]
	}
	for i := n - 1; i >= 0; i-- {
		if s.num(s.options[i]) < c {
			return s.options[i]
		}
	}
	return s.options[n-1]
}

// change moves the selected setting one step, skipping values that do not
// fit with the others (CRIT must stay above WARN), then saves.
func (m *Model) change(dir int) tea.Cmd {
	s := settings[m.setSel]
	v := s.get(m)
	for range s.options {
		v = s.nextValue(v, dir)
		if s.name == "warn_percent" && percentNum(v) >= m.cfg.Options.CritPercent ||
			s.name == "crit_percent" && percentNum(v) <= m.cfg.Options.WarnPercent {
			continue
		}
		s.set(m, v)
		return m.save()
	}
	return nil
}

// savedMsg reports a finished save.
type savedMsg struct{ err error }

// save writes the settings file off the UI loop. One save runs at a time;
// a change made meanwhile is saved when it ends, so the file always ends
// with the newest settings.
func (m *Model) save() tea.Cmd {
	if m.cfg.SettingsFile == "" {
		return nil
	}
	if m.saving {
		m.saveAgain = true
		return nil
	}
	m.saving = true
	path, c := m.cfg.SettingsFile, m.saved
	return func() tea.Msg { return savedMsg{config.Save(path, c)} }
}

func (m *Model) saveDone(msg savedMsg) tea.Cmd {
	m.saving, m.saveErr = false, msg.err
	m.savedOnce = m.savedOnce || msg.err == nil
	if m.saveAgain {
		m.saveAgain = false
		return m.save()
	}
	return nil
}

func (m Model) settingsKey(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc", "backspace", ",":
		m.mode = modeMain
	case "up", "k":
		m.setSel = max(0, m.setSel-1)
	case "down", "j":
		m.setSel = min(len(settings)-1, m.setSel+1)
	case "right", "l", "enter", "space":
		return m, m.change(1)
	case "left", "h":
		return m, m.change(-1)
	}
	return m, nil
}

func (m Model) settingsBody() []string {
	lines := []string{stAccent.Bold(true).Render("Settings")}
	switch {
	case m.cfg.SettingsFile == "":
		lines = append(lines, stWarn.Render("Changes last for this session only: "+m.cfg.SettingsNote))
	case m.saveErr != nil:
		lines = append(lines, stCrit.Render("Not saved: "+m.saveErr.Error()))
	case m.savedOnce:
		lines = append(lines, stDim.Render("Saved to "+tilde(m.cfg.SettingsFile)))
	default:
		lines = append(lines, stDim.Render("Changes are saved to "+tilde(m.cfg.SettingsFile)))
	}
	lines = append(lines, "")
	for i, s := range settings {
		value := "< " + s.get(&m) + " >"
		line := fmt.Sprintf(" %-15s %-18s", s.name, value)
		if i == m.setSel {
			line = stSel.Render(line)
		}
		lines = append(lines, line+"  "+stDim.Render(s.about))
	}

	r := m.cfg.Recorder
	lines = append(lines, "", stAccent.Bold(true).Render("Recorder service"),
		stDim.Render("Edit "+config.SystemPath+", then: sudo systemctl restart swapwatch"))
	if m.cfg.RecorderErr != nil {
		return append(lines, stWarn.Render(m.cfg.RecorderErr.Error()))
	}
	return append(lines,
		fmt.Sprintf(" %-15s %s", "interval", r.Interval),
		fmt.Sprintf(" %-15s %d", "keep_days", r.KeepDays),
		fmt.Sprintf(" %-15s %d", "top_processes", r.TopProcesses))
}

// tilde shortens a path in the home folder to ~/...
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || home == "/" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + rest
	}
	return path
}
