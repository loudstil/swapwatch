package ui

import (
	"charm.land/lipgloss/v2"
)

// The styles every view draws with. setTheme replaces them; there is one
// screen per process, so package-level styles are enough. Status always
// comes with a word (OK, WARN, CRIT), never colour alone, and with
// NO_COLOR or a colourless terminal the screen reads the same.
var (
	stOK, stWarn, stCrit lipgloss.Style
	stAccent, stDim      lipgloss.Style
	stBold, stSel        lipgloss.Style
	stPeak               lipgloss.Style // the graph column holding the peak
)

// palette is a theme's colours, from the prototype. Bubble Tea brings them
// down to 256 or 16 colours when the terminal has fewer.
type palette struct {
	ok, warn, crit, accent, dim string
	bold                        bool // status and accent text is bold
}

var themes = map[string]palette{
	// For dark terminal backgrounds.
	"dark": {ok: "#7fd18b", warn: "#f2c14e", crit: "#ff7d6e", accent: "#f29fd0", dim: "#b897ab"},
	// For light backgrounds: darker shades that keep their contrast.
	"light": {ok: "#1d7a34", warn: "#8a5a00", crit: "#b92a1c", accent: "#8d2468", dim: "#765768"},
	// Bright colours, bold text and no faint text, for any background
	// that is dark.
	"high-contrast": {ok: "#5dff7a", warn: "#ffe600", crit: "#ff8a80", accent: "#7ee7ff", dim: "#dddddd", bold: true},
}

// defaultTheme is used for an unknown name.
const defaultTheme = "dark"

func init() { setTheme(defaultTheme) }

// setTheme switches every style to the named theme.
func setTheme(name string) {
	p, ok := themes[name]
	if !ok {
		p = themes[defaultTheme]
	}
	fg := func(c string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Bold(p.bold)
	}
	stOK, stWarn, stCrit, stAccent = fg(p.ok), fg(p.warn), fg(p.crit), fg(p.accent)
	stDim = lipgloss.NewStyle().Foreground(lipgloss.Color(p.dim))
	stBold = lipgloss.NewStyle().Bold(true)
	stSel = lipgloss.NewStyle().Reverse(true).Bold(true)
	stPeak = lipgloss.NewStyle().Background(lipgloss.Color(p.accent))
}
