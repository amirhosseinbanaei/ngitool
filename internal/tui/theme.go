package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// Theme is how the dashboard draws: colour or not, Unicode or ASCII, the
// terminal's background once known, and the palette's name.
type Theme struct {
	Color bool // false: no colour at all (NO_COLOR, --no-color, TERM=dumb)
	ASCII bool // a locale that is not UTF-8, or TERM=dumb
	// Dark is the terminal's background once it reported it; until then the
	// dark variant is used and no Surface background is drawn.
	Dark *bool
	Name string // ui.Themes()
	st   *styles
}

// Compile builds the palette's styles; the model calls it when the theme,
// the background or the colour mode changes, never per frame.
func (t Theme) Compile() Theme {
	t.st = newStyles(t)
	return t
}

// UTF8Locale reports whether the first of LC_ALL, LC_CTYPE and LANG that is
// set names UTF-8.
func UTF8Locale(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := getenv(k); v != "" {
			v = strings.ToLower(v)
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return false
}

// paint is a compiled style: the escape sequences around the text.
type paint struct{ pre, post string }

// S wraps s in the style.
func (p paint) S(s string) string {
	if p.pre == "" || s == "" {
		return s
	}
	return p.pre + s + p.post
}

func paintOf(st lipgloss.Style) paint {
	r := st.Render("x")
	i := strings.IndexByte(r, 'x')
	if i <= 0 {
		return paint{}
	}
	return paint{pre: r[:i], post: r[i+1:]}
}

// styles is every style of one palette.
type styles struct {
	pal       ui.Palette
	color     bool
	surfaceOn bool // a Surface background is drawn: colour on and the background known

	text, muted, faint, accent, accentBold, soft, ok, warn, err, key, bold paint
	okBold, warnBold, errBold                                              paint
	titleFocus, titleBlur, borderFocus, borderBlur                         paint
	pill, pillMuted, surface, dangerRev, textRev, danger                   paint

	brand string   // the wordmark in the header, in the gradient
	logo  []string // the empty-state logo, in the gradient
}

func newStyles(t Theme) *styles {
	dark := t.Dark == nil || *t.Dark
	p := ui.ThemePalette(t.Name, dark)
	st := &styles{pal: p, color: t.Color, surfaceOn: t.Color && t.Dark != nil}
	ns := lipgloss.NewStyle
	fg := func(h ui.Hex) lipgloss.Style { return ns().Foreground(lipgloss.Color(string(h))) }
	st.bold = paintOf(ns().Bold(true))
	if !t.Color {
		// No colour at all: hierarchy from bold and faint, meaning from the symbols.
		faint := paintOf(ns().Faint(true))
		st.muted, st.faint, st.borderBlur, st.titleBlur = faint, faint, faint, faint
		st.accentBold, st.titleFocus, st.okBold, st.warnBold, st.errBold = st.bold, st.bold, st.bold, st.bold, st.bold
		st.pill = paintOf(ns().Reverse(true))
		st.pillMuted, st.dangerRev, st.textRev = st.pill, st.pill, st.pill
		st.brand = st.bold.S(brandText(t.ASCII))
		st.logo = logoArt(t.ASCII)
		return st
	}
	st.text = paintOf(fg(p.Text))
	st.muted = paintOf(fg(p.Muted))
	st.faint = paintOf(fg(p.Faint))
	st.accent = paintOf(fg(p.Accent))
	st.accentBold = paintOf(fg(p.Accent).Bold(true))
	st.soft = paintOf(fg(p.AccentSoft))
	st.ok = paintOf(fg(p.OK))
	st.warn = paintOf(fg(p.Warn))
	st.err = paintOf(fg(p.Err))
	st.key = paintOf(fg(p.Key))
	st.danger = paintOf(fg(p.Danger))
	st.okBold = paintOf(fg(p.OK).Bold(true))
	st.warnBold = paintOf(fg(p.Warn).Bold(true))
	st.errBold = paintOf(fg(p.Err).Bold(true))
	st.titleFocus = st.accentBold
	st.titleBlur = st.muted
	st.borderFocus = st.accent
	st.borderBlur = st.faint
	st.pill = paintOf(fg(p.Accent).Reverse(true))
	st.pillMuted = paintOf(fg(p.Muted).Reverse(true))
	st.dangerRev = paintOf(fg(p.Danger).Reverse(true))
	st.textRev = paintOf(fg(p.Text).Reverse(true))
	if st.surfaceOn {
		st.surface = paintOf(ns().Background(lipgloss.Color(string(p.Surface))))
	}
	st.brand = gradient([]string{brandText(t.ASCII)}, p, true)[0]
	st.logo = gradient(logoArt(t.ASCII), p, false)
	return st
}

// gradient paints each rune from Accent to AccentSoft by column.
func gradient(lines []string, p ui.Palette, bold bool) []string {
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	if w == 0 {
		return lines
	}
	cols := lipgloss.Blend1D(max(w, 2), lipgloss.Color(string(p.Accent)), lipgloss.Color(string(p.AccentSoft)))
	out := make([]string, len(lines))
	for i, l := range lines {
		var b strings.Builder
		for j, r := range []rune(l) {
			if r == ' ' {
				b.WriteRune(r)
				continue
			}
			b.WriteString(paintOf(lipgloss.NewStyle().Foreground(cols[j]).Bold(bold)).S(string(r)))
		}
		out[i] = b.String()
	}
	return out
}

// onSurface draws line (exactly w cells) on the Surface background, carrying
// it through every reset inside. Without a known background it is unchanged.
func (st *styles) onSurface(line string) string {
	if !st.surfaceOn {
		return line
	}
	bg := st.surface.pre
	return bg + strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+bg) + "\x1b[m"
}

// Ellipsis is "…", or "..." in ASCII mode.
func (t Theme) Ellipsis() string {
	if t.ASCII {
		return "..."
	}
	return "…"
}

// Dash stands in for a missing value.
func (t Theme) Dash() string {
	if t.ASCII {
		return "-"
	}
	return "—"
}

// Truncate cuts s (which may hold styles) to w cells, ending with the ellipsis.
func (t Theme) Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	tail := t.Ellipsis()
	if ansi.StringWidth(tail) >= w {
		return ansi.Truncate(s, w, "")
	}
	return ansi.Truncate(s, w, tail)
}

// Pad truncates or pads s to exactly w cells.
func (t Theme) Pad(s string, w int) string {
	s = t.Truncate(s, w)
	if n := ansi.StringWidth(s); n < w {
		s += strings.Repeat(" ", w-n)
	}
	return s
}

// sym is a symbol with its ASCII form.
func (t Theme) sym(uni, asc string) string {
	if t.ASCII {
		return asc
	}
	return uni
}
