package ui

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// Palette is one dashboard theme variant as named roles. Next to theme.go
// it is the only place that holds hex colours: the dashboard (internal/tui)
// builds every style from these roles. OK, Warn, Err and Key carry the same
// meaning as the CLI roles of the same names (docs/ux.md section 1).
type Palette struct {
	Accent     Hex // focused borders and titles, the selection bar, the wordmark
	AccentSoft Hex // the wordmark gradient's far end
	Text       Hex // body text
	Muted      Hex // labels, ages, hints
	Faint      Hex // unfocused borders
	Surface    Hex // modal and selected-row background, only once the background is known
	OK         Hex // up, running, verified
	Warn       Hex // stale, stopped, expiring, lines missing
	Err        Hex // down, detached, failed, expired
	Key        Hex // commands and keys the user types
	Danger     Hex // destructive buttons
}

// Themes are the dashboard's themes in the order t cycles through them, the
// default first: ngitool's own accent family, then teal and violet.
func Themes() []string { return []string{"ngitool", "teal", "violet"} }

// DefaultTheme is used when nothing chooses one.
const DefaultTheme = "ngitool"

// ValidTheme reports whether name is one of Themes.
func ValidTheme(name string) bool { return slices.Contains(Themes(), name) }

// The backgrounds the palettes are tuned against (TestContrast).
const (
	DarkBackground  Hex = "#1E1E1E"
	LightBackground Hex = "#FFFFFF"
)

// ThemePalette returns a theme's dark or light variant; an unknown name is
// the default. Status roles are shared by the three themes so a state reads
// the same in each; the default theme's Accent is the CLI's Accent.
func ThemePalette(name string, dark bool) Palette {
	p := Palette{OK: colOK.Light, Warn: colWarn.Light, Err: colErr.Light, Key: colKey.Light, Danger: colDanger.Light}
	if dark {
		p = Palette{OK: colOK.Dark, Warn: colWarn.Dark, Err: colErr.Dark, Key: colKey.Dark, Danger: colDanger.Dark}
	}
	type roles struct{ accent, soft, text, muted, faint, surface Hex }
	var r roles
	switch name {
	case "teal":
		r = roles{"#0F766E", "#0369A1", "#1E293B", "#526173", "#7F8FA3", "#EDF5F4"}
		if dark {
			r = roles{"#2DD4BF", "#7DD3FC", "#E2E8F0", "#94A3B8", "#64748B", "#1F3236"}
		}
	case "violet":
		r = roles{"#7C3AED", "#C026D3", "#18181B", "#52525B", "#8B8B94", "#F4F0FF"}
		if dark {
			r = roles{"#A78BFA", "#F0ABFC", "#E4E4E7", "#A1A1AA", "#71717A", "#2A2633"}
		}
	default: // ngitool: GitHub-like greys around the CLI's accent blue
		r = roles{colAccent.Light, "#8250DF", "#1F2328", "#59636E", "#8C959F", "#EEF4FC"}
		if dark {
			r = roles{colAccent.Dark, "#BC8CFF", "#E6EDF3", "#9198A1", "#6E7681", "#1F2A3A"}
		}
	}
	p.Accent, p.AccentSoft, p.Text, p.Muted, p.Faint, p.Surface = r.accent, r.soft, r.text, r.muted, r.faint, r.surface
	return p
}

// relativeLuminance is WCAG 2's relative luminance of a "#RRGGBB" colour.
func relativeLuminance(hex Hex) float64 {
	v, err := strconv.ParseUint(strings.TrimPrefix(string(hex), "#"), 16, 32)
	if err != nil {
		return 0
	}
	lin := func(c uint64) float64 {
		s := float64(c) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(v>>16&0xff) + 0.7152*lin(v>>8&0xff) + 0.0722*lin(v&0xff)
}

// ContrastRatio is WCAG 2's contrast ratio of two "#RRGGBB" colours, 1 to 21.
func ContrastRatio(a, b Hex) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
