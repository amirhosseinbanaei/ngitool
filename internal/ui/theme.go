// Package ui is NgiTool's terminal kit: one theme, width-aware layout,
// spinners, panels and the interactive prompts. Commands never write colour
// codes themselves; they call the role functions below. docs/ux.md is the
// rulebook this package implements.
package ui

import (
	"image/color"
	"os"
	"strings"
	"sync"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"golang.org/x/term"
)

// Hex is one colour as "#RRGGBB". Only this file and palette.go (the
// dashboard's themes) hold hex values.
type Hex string

// RoleColor is a role's light and dark value.
type RoleColor struct{ Light, Dark Hex }

// The semantic roles. This is the only place colours are defined; the
// light/dark pairs keep them readable on light and dark terminals.
var (
	colAccent = RoleColor{Light: "#0969DA", Dark: "#58A6FF"}
	colOK     = RoleColor{Light: "#1A7F37", Dark: "#3FB950"}
	colWarn   = RoleColor{Light: "#9A6700", Dark: "#D29922"}
	colErr    = RoleColor{Light: "#CF222E", Dark: "#F85149"}
	colMuted  = RoleColor{Light: "#6E7781", Dark: "#8B949E"}
	colKey    = RoleColor{Light: "#8250DF", Dark: "#D2A8FF"}
	colDanger = RoleColor{Light: "#A40E26", Dark: "#FF7B72"}
	colOnFill = RoleColor{Light: "#FFFFFF", Dark: "#0D1117"} // text on an Accent fill
)

var (
	enabled bool // colour on
	outTTY  bool // stdout is a terminal
	inTTY   bool // stdin is a terminal
	// profile is what the terminal can show; colours are converted to it.
	profile = colorprofile.TrueColor
	// The terminal's background, asked once (OSC 11) the first time a
	// colour is drawn, and only when colour is on.
	darkOnce sync.Once
	dark     = true
)

func init() { Init(false) }

// Init decides once whether output is styled. Colour is off with NO_COLOR
// (any value), TERM=dumb, --no-color, or when stdout is not a terminal; the
// text stays the same, only the styling goes.
func Init(noColor bool) {
	outTTY = term.IsTerminal(int(os.Stdout.Fd()))
	inTTY = term.IsTerminal(int(os.Stdin.Fd()))
	_, nc := os.LookupEnv("NO_COLOR")
	enabled = outTTY && !noColor && !nc && os.Getenv("TERM") != "dumb"
	if enabled {
		profile = colorprofile.Detect(os.Stdout, os.Environ())
		if profile <= colorprofile.ASCII {
			profile = colorprofile.ANSI
		}
	}
}

// AssumeDark records the terminal's background without asking it. The
// dashboard calls it before it takes the terminal, so nothing queries the
// terminal while Bubble Tea reads it.
func AssumeDark(d bool) {
	darkOnce.Do(func() {})
	dark = d
}

// isDark asks the terminal for its background once, only on a terminal.
func isDark() bool {
	darkOnce.Do(func() {
		if inTTY && outTTY {
			dark = lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
		}
	})
	return dark
}

// Color is the role's colour for this terminal's background and profile.
func (c RoleColor) Color() color.Color {
	h := c.Dark
	if !isDark() {
		h = c.Light
	}
	return profile.Convert(lipgloss.Color(string(h)))
}

// SetColor forces colour on or off (tests, --json).
func SetColor(on bool) {
	enabled = on
	if on {
		profile = colorprofile.TrueColor
		AssumeDark(true)
	}
}

// ColorEnabled reports whether styling is on.
func ColorEnabled() bool { return enabled }

func style(c RoleColor) lipgloss.Style {
	if !enabled {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(c.Color())
}

func paint(st lipgloss.Style, s string) string {
	if !enabled || s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = st.Render(l)
		}
	}
	return strings.Join(lines, "\n")
}

// Role painters. Every command styles text through these.
func Accent(s string) string { return paint(style(colAccent), s) }
func OK(s string) string     { return paint(style(colOK), s) }
func Warn(s string) string   { return paint(style(colWarn), s) }
func Err(s string) string    { return paint(style(colErr), s) }
func Muted(s string) string  { return paint(style(colMuted), s) }
func Key(s string) string    { return paint(style(colKey), s) }
func Danger(s string) string { return paint(style(colDanger).Bold(true), s) }
func Bold(s string) string   { return paint(lipgloss.NewStyle().Bold(true), s) }

// Series colours the i-th of several parallel things (a service's prefix
// in compose output) with the roles in turn; plain output keeps the text.
func Series(i int, s string) string {
	cols := []RoleColor{colAccent, colKey, colOK, colWarn}
	return paint(style(cols[((i%len(cols))+len(cols))%len(cols)]), s)
}

// AccentBold is the title style: the tool name, a focused option.
func AccentBold(s string) string { return paint(style(colAccent).Bold(true), s) }

// huhTheme styles the interactive prompts with the same roles.
func huhTheme() huh.Theme {
	return huh.ThemeFunc(func(bool) *huh.Styles { return huhStyles() })
}

func huhStyles() *huh.Styles {
	t := huh.ThemeBase(isDark())
	plain := lipgloss.NewStyle()
	for _, f := range []*huh.FieldStyles{&t.Focused, &t.Blurred} {
		f.Base = plain
		f.Title = plain
		f.Description = style(colMuted)
		f.ErrorIndicator = style(colErr).SetString(" " + SymErr)
		f.ErrorMessage = style(colErr).SetString(SymErr)
		f.SelectSelector = style(colAccent).SetString(SymPointer + " ")
		f.Option = plain
		f.NextIndicator = style(colMuted).SetString(" →")
		f.PrevIndicator = style(colMuted).SetString("← ")
		f.MultiSelectSelector = style(colAccent).SetString(SymPointer + " ")
		f.SelectedOption = style(colAccent)
		f.SelectedPrefix = style(colOK).SetString(SymChecked + " ")
		f.UnselectedOption = plain
		f.UnselectedPrefix = style(colMuted).SetString(SymUnchecked + " ")
		f.TextInput.Cursor = style(colAccent)
		f.TextInput.Placeholder = style(colMuted)
		f.TextInput.Prompt = style(colAccent)
		f.TextInput.Text = plain
		f.FocusedButton = style(colAccent).Bold(true).Padding(0, 1)
		f.BlurredButton = style(colMuted).Padding(0, 1)
		f.Card = plain
		f.NoteTitle = plain.Bold(true)
	}
	if enabled {
		t.Focused.FocusedButton = lipgloss.NewStyle().Foreground(colOnFill.Color()).
			Background(colAccent.Color()).Bold(true).Padding(0, 1)
	}
	t.Blurred.SelectSelector = plain.SetString("  ")
	t.Blurred.MultiSelectSelector = plain.SetString("  ")
	t.Help.ShortKey = style(colMuted)
	t.Help.ShortDesc = style(colMuted)
	t.Help.ShortSeparator = style(colMuted)
	return t
}
