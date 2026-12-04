package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Layout thresholds (docs/ux.md section 13).
const (
	narrowWidth = 60  // under: one panel at a time, Enter opens the detail full-screen
	wideWidth   = 100 // from: list left, detail right; between: detail below the list
	chromeMinH  = 16  // under: one-line header and command bar
	listMinW    = 36
	logoMinH    = 12 // under: the empty state drops the logo
)

// rect is a screen region in cells.
type rect struct{ x, y, w, h int }

func (r rect) has(x, y int) bool {
	return r.w > 0 && r.h > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// layout is where everything goes for the current size and mode; Render and
// the mouse code both read it, so a click lands where the row was drawn.
type layout struct {
	full                  bool // the command bar has a border
	fullHeader, wideToast bool
	header, tabs, body    rect
	bar                   rect
	list, detail          rect // zero when not shown
	footer                int
	tabHits               [sectionCount][2]int // x ranges of the tabs
}

func (m Model) layout() layout {
	w, h := max(m.width, 1), max(m.height, 1)
	var L layout
	L.full = h >= chromeMinH
	L.fullHeader = L.full && w >= narrowWidth
	L.wideToast = L.full && w >= wideWidth
	hh, th, bh := 1, 1, 1
	if L.full {
		bh = 3
	}
	if L.fullHeader {
		hh = 4
	}
	if h < 5 {
		th, bh = 0, 0
	}
	if h < 3 {
		hh = 0
	}
	L.footer = h - 1
	L.header = rect{0, 0, w, hh}
	L.tabs = rect{0, hh, w, th}
	bodyH := max(0, h-hh-th-bh-1)
	L.body = rect{0, hh + th, w, bodyH}
	L.bar = rect{0, hh + th + bodyH, w, bh}
	L.tabHits = m.tabHits(w)
	if bodyH == 0 {
		return L
	}
	y := L.body.y
	switch {
	case m.emptyState():
	case m.mode == modeDetail:
		L.detail = L.body
	case w < narrowWidth:
		L.list = L.body
	case w < wideWidth:
		lh := m.mediumListHeight(bodyH)
		L.list = rect{0, y, w, lh}
		if bodyH-lh >= 4 {
			L.detail = rect{0, y + lh, w, bodyH - lh}
		} else {
			L.list.h = bodyH
		}
	default:
		lw := max(listMinW, w*45/100)
		L.list = rect{0, y, lw, bodyH}
		L.detail = rect{lw, y, w - lw, bodyH}
	}
	return L
}

// mediumListHeight gives the list what its rows need, up to half the body.
func (m Model) mediumListHeight(bodyH int) int {
	lh := min(bodyH/2, max(len(m.rows), 2)+2)
	return max(4, min(lh, bodyH))
}

// emptyState: data has come and NgiTool manages nothing yet, on the
// Overview or Routes section.
func (m Model) emptyState() bool {
	d := m.data
	return d != nil && len(d.Routes) == 0 && len(d.Apps) == 0 && len(d.Certs) == 0 && len(d.Accounts) == 0 &&
		(m.section == secOverview || m.section == secRoutes) && m.mode != modeDetail
}

// syncLayout records the layout for mouse hits and scrolls the list to the
// cursor; Update calls it after every message, so View stays pure.
func (m *Model) syncLayout() {
	m.lay = m.layout()
	m.listRows = max(0, m.lay.list.h-2)
	h := max(1, m.listRows)
	s := m.section
	if m.cursor[s] < m.offset[s] {
		m.offset[s] = m.cursor[s]
	}
	if m.cursor[s] >= m.offset[s]+h {
		m.offset[s] = m.cursor[s] - h + 1
	}
	m.offset[s] = max(0, min(m.offset[s], len(m.rows)-h))
}

// View draws the whole screen: exactly height lines, each cut to the width.
func (m Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = m.windowTitle()
	return v
}

func (m Model) windowTitle() string {
	c := m.counts()
	if c.down > 0 {
		return fmt.Sprintf("NgiTool %s %d down", m.dot(), c.down)
	}
	return "NgiTool"
}

// Render returns the screen as text; View wraps it, tests call it.
func (m Model) Render() string {
	w, h := max(m.width, 1), max(m.height, 1)
	L := m.layout()
	lines := make([]string, h)
	put := func(y int, ls []string) {
		for i, l := range ls {
			if y+i >= 0 && y+i < h {
				lines[y+i] = l
			}
		}
	}
	put(L.header.y, m.headerLines(w, L.header.h))
	if L.tabs.h > 0 {
		put(L.tabs.y, []string{m.tabLine(w)})
	}
	put(L.body.y, m.bodyLines(L))
	put(L.bar.y, m.barLines(w, L.bar.h))
	lines[L.footer] = m.footer(w, L)
	for i, l := range lines {
		lines[i] = m.theme.Pad(l, w)
	}
	// Overlays, the topmost last; they never move the layout.
	if pop := m.popupLines(L); len(pop) > 0 {
		overlay(lines, pop, 0, L.bar.y-len(pop), w)
	}
	if box := m.toastBox(L); len(box) > 0 {
		overlay(lines, box, max(0, w-ansi.StringWidth(box[0])-1), L.bar.y-len(box), w)
	}
	if box := m.modalLines(); len(box) > 0 {
		bw := ansi.StringWidth(box[0])
		overlay(lines, box, max(0, (w-bw)/2), max(0, (h-len(box))/2), w)
	}
	for i, l := range lines {
		lines[i] = m.theme.Truncate(l, w)
	}
	return strings.Join(lines, "\n")
}

// overlay draws box over base (lines exactly w cells) at x, y.
func overlay(base, box []string, x, y, w int) {
	for i, b := range box {
		row := y + i
		if row < 0 || row >= len(base) {
			continue
		}
		bw := ansi.StringWidth(b)
		left := ansi.Truncate(base[row], x, "")
		if lw := ansi.StringWidth(left); lw < x {
			left += strings.Repeat(" ", x-lw)
		}
		right := ""
		if x+bw < w {
			right = ansi.TruncateLeft(base[row], x+bw, "")
			if over := ansi.StringWidth(right) - (w - x - bw); over > 0 {
				right = ansi.TruncateLeft(base[row], x+bw+over, strings.Repeat(" ", over))
			}
		}
		base[row] = left + "\x1b[m" + b + "\x1b[m" + right
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Age formats a duration compactly: 12s, 5m, 3h, 2d.
func Age(d time.Duration) string {
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// fit pads or cuts lines to exactly n.
func fit(lines []string, n int) []string {
	if n <= 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, lines)
	return out
}

func (m Model) dot() string { return m.theme.sym("·", "-") }

// spread puts left at the start and right at the end of w cells, dropping
// right when both do not fit.
func (m Model) spread(left, right string, w int) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	if right == "" || lw+rw+2 > w {
		return m.theme.Truncate(left, w)
	}
	return left + strings.Repeat(" ", w-lw-rw) + right
}

// ── panels ───────────────────────────────────────────────────────────────────

func (m Model) border() (tl, tr, bl, br, hz, vt string) {
	if m.theme.ASCII {
		return "+", "+", "+", "+", "-", "|"
	}
	return "╭", "╮", "╰", "╯", "─", "│"
}

// panel draws a w×h box: title in the top edge, foot at the right of the
// bottom edge, body lines inside cut or padded to w-2.
func (m Model) panel(title, foot string, w, h int, focused bool, body []string) []string {
	if h <= 0 {
		return nil
	}
	if w < 2 {
		return make([]string, h)
	}
	tl, tr, bl, br, hz, vt := m.border()
	bp := m.theme.st.borderBlur
	if focused {
		bp = m.theme.st.borderFocus
	}
	out := make([]string, 0, h)
	out = append(out, m.edge(tl, hz, tr, title, w, bp, false))
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		out = append(out, bp.S(vt)+m.theme.Pad(l, w-2)+bp.S(vt))
	}
	if h >= 2 {
		out = append(out, m.edge(bl, hz, br, foot, w, bp, true))
	}
	return out
}

// edge is a border line with an optional label.
func (m Model) edge(l, hz, r, label string, w int, bp paint, right bool) string {
	if label == "" || w < 8 {
		return bp.S(l + strings.Repeat(hz, max(0, w-2)) + r)
	}
	label = m.theme.Truncate(label, w-6)
	fill := w - ansi.StringWidth(label) - 5
	if right {
		return bp.S(l+strings.Repeat(hz, fill)) + " " + label + " " + bp.S(hz+r)
	}
	return bp.S(l+hz) + " " + label + " " + bp.S(strings.Repeat(hz, fill)+r)
}

func (m Model) titleText(s string, focused bool) string {
	if focused {
		return m.theme.st.titleFocus.S(s)
	}
	return m.theme.st.titleBlur.S(s)
}

// ── header and tabs ──────────────────────────────────────────────────────────

// countBadges are the header's non-zero counts.
func (m Model) countBadges(words bool) []string {
	st, t := m.theme.st, m.theme
	c := m.counts()
	var out []string
	add := func(n int, sym, word string, p paint) {
		if n == 0 {
			return
		}
		s := sym + " " + strconv.Itoa(n)
		if words {
			s += " " + word
		}
		out = append(out, p.S(s))
	}
	add(c.down, t.sym("✖", "x"), "down", st.errBold)
	add(c.detached, t.sym("✖", "x"), "detached", st.errBold)
	add(c.linesGone, "!", "lines missing", st.warnBold)
	add(c.expired, t.sym("✖", "x"), "expired", st.errBold)
	add(c.failing, t.sym("✖", "x"), "DNS failing", st.errBold)
	add(c.up, t.sym("●", "*"), "up", st.ok)
	add(c.stale, t.sym("◍", "~"), "stale", st.warn)
	add(c.expiring, "!", "expiring", st.warn)
	if words {
		add(c.running, t.sym("◫", "C"), "apps running", st.text)
		add(c.stopped, t.sym("○", "o"), "apps stopped", st.muted)
	}
	return out
}

// compactCounts is the one-line header's summary in at most w cells:
// errors, warnings and routes up, in words when they fit.
func (m Model) compactCounts(w int) string {
	st, t := m.theme.st, m.theme
	c := m.counts()
	errs := c.down + c.detached + c.expired + c.failing
	warns := c.linesGone + c.stale + c.expiring
	build := func(words bool) string {
		var parts []string
		add := func(n int, sym, one, many string, p paint) {
			if n == 0 {
				return
			}
			s := sym + " " + strconv.Itoa(n)
			if words {
				s += " " + one
				if n != 1 {
					s = sym + " " + strconv.Itoa(n) + " " + many
				}
			}
			parts = append(parts, p.S(s))
		}
		add(errs, t.sym("✖", "x"), "error", "errors", st.errBold)
		add(warns, "!", "warning", "warnings", st.warnBold)
		add(c.up, t.sym("●", "*"), "up", "up", st.ok)
		if len(parts) == 0 {
			return ""
		}
		return "  " + strings.Join(parts, " ")
	}
	if s := build(true); ansi.StringWidth(s) <= w {
		return s
	}
	if s := build(false); ansi.StringWidth(s) <= w {
		return s
	}
	return ""
}

func (m Model) freshness() string {
	st := m.theme.st
	now := m.opts.Now()
	switch {
	case m.checking:
		return st.accent.S(m.spinnerFrame()) + st.muted.S(" checking routes"+m.theme.Ellipsis())
	case m.doctoring:
		return st.accent.S(m.spinnerFrame()) + st.muted.S(" running doctor"+m.theme.Ellipsis())
	case m.loadErr != "":
		return st.err.S("refresh failed")
	case m.data != nil:
		return st.muted.S(m.theme.sym("↻ ", "updated ") + Age(now.Sub(m.data.Taken)) + " ago")
	}
	return st.muted.S("loading" + m.theme.Ellipsis())
}

func (m Model) headerLines(w, h int) []string {
	if h <= 0 {
		return nil
	}
	st := m.theme.st
	brand := st.brand
	if m.opts.Version != "" {
		brand += " " + st.muted.S(m.opts.Version)
	}
	if h < 4 {
		left := st.brand
		if m.opts.ReadOnly {
			left += " " + st.warnBold.S("read-only")
		}
		left += m.compactCounts(w - ansi.StringWidth(left) - 2)
		return []string{m.spread(left, m.freshness(), w)}
	}
	iw := w - 4
	counts := strings.Join(m.countBadges(true), "  ")
	if counts == "" && m.data != nil {
		counts = st.muted.S("nothing to report")
		if len(m.data.Routes) == 0 {
			counts = st.muted.S("no routes yet")
		}
	}
	right := ""
	if m.opts.ReadOnly {
		right = st.warnBold.S("read-only") + st.muted.S(" "+m.dot()+" actions need root")
	} else if m.data != nil && m.data.FrontDoor != "" {
		right = st.muted.S("front door ") + st.text.S(m.data.FrontDoor)
	}
	body := []string{" " + m.spread(brand, m.freshness(), iw), " " + m.spread(counts, right, iw)}
	return m.panel("", "", w, 4, false, body)
}

// tabLabel is a tab's text: "2 Routes", or the number alone when narrow.
func (m Model) tabLabel(s section, short bool) string {
	if short && s != m.section {
		return strconv.Itoa(int(s) + 1)
	}
	return strconv.Itoa(int(s)+1) + " " + sectionShort[s]
}

// tabsShort reports whether only the current tab gets its name.
func (m Model) tabsShort(w int) bool {
	n := 1
	for s := range sectionCount {
		n += ansi.StringWidth(m.tabLabel(s, false)) + 2
	}
	return n > w
}

func (m Model) tabHits(w int) [sectionCount][2]int {
	var out [sectionCount][2]int
	short := m.tabsShort(w)
	x := 1
	for s := range sectionCount {
		lw := ansi.StringWidth(m.tabLabel(s, short)) + 2
		out[s] = [2]int{x, x + lw}
		x += lw
	}
	return out
}

func (m Model) tabLine(w int) string {
	st := m.theme.st
	short := m.tabsShort(w)
	errs := m.sectionErrors()
	var b strings.Builder
	b.WriteString(" ")
	for s := range sectionCount {
		label := m.tabLabel(s, short)
		switch {
		case s == m.section:
			b.WriteString(st.pill.S(" " + label + " "))
		case errs[s]:
			num, rest, _ := strings.Cut(label, " ")
			text := st.errBold.S(num)
			if rest != "" {
				text += " " + st.muted.S(rest)
			}
			b.WriteString(" " + text + " ")
		default:
			b.WriteString(st.muted.S(" " + label + " "))
		}
	}
	return m.theme.Truncate(b.String(), w)
}

// ── body ─────────────────────────────────────────────────────────────────────

func (m Model) bodyLines(L layout) []string {
	r := L.body
	if r.h <= 0 {
		return nil
	}
	if m.emptyState() {
		return m.emptyLines(r)
	}
	if L.detail.w > 0 && L.list.w > 0 && L.detail.y == L.list.y {
		left, right := m.listPanel(L.list), m.detailPanel(L.detail)
		out := make([]string, r.h)
		for i := range out {
			l, rt := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				rt = right[i]
			}
			out[i] = m.theme.Pad(l, L.list.w) + rt
		}
		return out
	}
	var out []string
	if L.list.h > 0 {
		out = append(out, m.listPanel(L.list)...)
	}
	if L.detail.h > 0 {
		out = append(out, m.detailPanel(L.detail)...)
	}
	return out
}

// listTitle is the list panel's title: the section, its count and filter.
func (m Model) listTitle(focused bool) string {
	st := m.theme.st
	name := sectionTitles[m.section]
	if m.section == secOverview {
		name = "Problems"
	}
	title := m.titleText(name, focused)
	all := len(m.sectionRows(m.section))
	extra := []string{}
	if all > 0 {
		extra = append(extra, strconv.Itoa(all))
	}
	if f := m.filter[m.section]; f != "" {
		extra = append(extra, "filter "+f)
	}
	if len(extra) > 0 {
		title += st.muted.S(" " + m.dot() + " " + strings.Join(extra, " "+m.dot()+" "))
	}
	return title
}

func (m Model) listPanel(r rect) []string {
	st := m.theme.st
	focused := !m.focusDetail && m.mode == modeList && !m.barOn
	foot := ""
	if rows := r.h - 2; rows > 0 && len(m.rows) > rows {
		foot = st.muted.S(fmt.Sprintf("%d/%d", m.cursor[m.section]+1, len(m.rows)))
	}
	return m.panel(m.listTitle(focused), foot, r.w, r.h, focused, m.listLines(r.w-2, r.h-2))
}

// listLines draws the rows from the offset syncLayout keeps on the cursor.
func (m Model) listLines(iw, h int) []string {
	st := m.theme.st
	if m.data == nil {
		return []string{" " + st.muted.S("reading state"+m.theme.Ellipsis())}
	}
	if len(m.rows) == 0 {
		return m.emptyList(iw)
	}
	var out []string
	off := m.offset[m.section]
	for i := off; i < len(m.rows) && len(out) < h; i++ {
		out = append(out, m.rowLine(m.rows[i], iw, i == m.cursor[m.section]))
	}
	return out
}

// emptyList says why a list is empty and what makes it not.
func (m Model) emptyList(iw int) []string {
	st := m.theme.st
	if m.filter[m.section] != "" {
		return []string{"", " nothing matches", " " + st.muted.S("esc clears the filter")}
	}
	var what, next string
	switch m.section {
	case secOverview:
		out := []string{" " + st.ok.S(m.theme.sym("✔ ", "+ ")+"nothing needs attention"), ""}
		for _, l := range m.glance(nil, iw-2) {
			out = append(out, " "+l)
		}
		return out
	case secRoutes:
		what, next = "no routes yet", "a adds one"
	case secApps:
		what, next = "no linked apps", "a links a compose project"
	case secPools:
		what, next = "no pools", "a route with two targets makes one"
	case secCerts:
		what, next = "no certificates", "a adds one"
	case secDNS:
		what, next = "no DNS accounts", "a adds one"
	case secEdge:
		what, next = "no nginx found yet", "scanning runs every minute; R scans now"
	case secDoctor:
		if m.doctoring {
			return []string{"", " " + st.accent.S(m.spinnerFrame()) + " running every check" + m.theme.Ellipsis()}
		}
		what, next = "doctor has not run yet", "d runs every check"
	}
	return []string{"", " " + what, " " + st.muted.S(next)}
}

// rowLine is one list row, exactly iw cells: the selection bar, a space,
// the content, a space.
func (m Model) rowLine(it item, iw int, sel bool) string {
	st := m.theme.st
	cw := iw - 3
	if cw < 1 {
		return m.theme.Pad("", iw)
	}
	bar := " "
	if sel {
		bar = st.accent.S(m.theme.sym("▌", ">"))
	}
	line := bar + " " + m.theme.Pad(it.line(m, cw), cw) + " "
	if sel {
		line = st.onSurface(line)
	}
	return line
}

// detailPanel shows the selected row; scrolled with detailOff.
func (m Model) detailPanel(r rect) []string {
	st := m.theme.st
	focused := (m.focusDetail && m.mode == modeList) || m.mode == modeDetail
	cw, ih := r.w-4, r.h-2
	it := m.selected()
	var title string
	var body []string
	switch {
	case it != nil:
		title = it.title
		body = it.detail(m, cw)
	case m.section == secOverview && m.data != nil:
		title = "At a glance"
		body = m.glance(nil, cw)[1:]
	default:
		title = sectionTitles[m.section]
	}
	foot := ""
	if over := len(body) - ih; over > 0 {
		off := min(m.detailOff, over)
		body = body[off:]
		foot = st.muted.S(fmt.Sprintf("%d/%d", off+ih, over+ih))
	}
	for i, l := range body {
		body[i] = " " + l
	}
	return m.panel(m.titleText(m.theme.Truncate(title, max(1, r.w-8)), focused), foot, r.w, r.h, focused, body)
}

// ── empty state ──────────────────────────────────────────────────────────────

func (m Model) emptyLines(r rect) []string {
	st := m.theme.st
	var block []string
	if m.height >= logoMinH && r.h >= 9 {
		lw := 0
		for _, l := range st.logo {
			lw = max(lw, ansi.StringWidth(l))
		}
		pad := strings.Repeat(" ", max(0, (r.w-lw)/2))
		for _, l := range st.logo {
			block = append(block, pad+l)
		}
		block = append(block, "")
	}
	centre := func(s string) string {
		return strings.Repeat(" ", max(0, (r.w-ansi.StringWidth(s))/2)) + s
	}
	hint := "a adds a route " + m.dot() + " 3 links an app " + m.dot() + " / for commands"
	if r.w < 50 {
		hint = "a adds a route " + m.dot() + " / commands"
	}
	block = append(block, centre(st.bold.S("No routes yet")), centre(st.muted.S(hint)))
	if m.opts.ReadOnly {
		block = append(block, centre(st.warn.S("read-only: actions need root")))
	}
	top := max(0, (r.h-len(block))/2)
	return fit(append(make([]string, top), block...), r.h)
}

// ── command bar and footer ───────────────────────────────────────────────────

func (m Model) barLines(w, h int) []string {
	if h <= 0 {
		return nil
	}
	st := m.theme.st
	mark := m.theme.sym("› ", "> ")
	var content string
	switch {
	case m.barOn:
		content = st.accent.S(mark) + m.bar.View()
	case m.filter[m.section] != "":
		content = st.muted.S(mark) + st.text.S("filter "+m.filter[m.section]) + st.muted.S("  "+m.dot()+" esc clears")
	case w < narrowWidth:
		content = st.muted.S(mark + "/ commands " + m.dot() + " type to filter")
	default:
		content = st.muted.S(mark + "type / for commands " + m.dot() + " or start typing to filter")
	}
	if h >= 3 {
		return m.panel("", "", w, 3, m.barOn, []string{" " + content})
	}
	return []string{content}
}

// hints are the footer's key hints for the current state.
func (m Model) hints() []string {
	move := m.theme.sym("↑↓", "jk") + " move"
	switch {
	case m.barOn && m.barCommand():
		return []string{"tab complete", m.theme.sym("↑↓", "jk") + " choose", "enter run", "esc cancel"}
	case m.barOn:
		return []string{"enter keep", move, "esc clear"}
	}
	switch m.mode {
	case modeDetail:
		return []string{m.theme.sym("↑↓", "jk") + " scroll", "esc back"}
	case modeHelp:
		return []string{m.theme.sym("↑↓", "jk") + " scroll", "any key closes"}
	case modeConfirm, modeRebuild:
		return []string{m.theme.sym("←→", "hl") + " choose", "enter confirm", "esc cancel"}
	}
	keys := m.sectionKeys()
	if m.opts.ReadOnly {
		keys = []string{"read-only"}
	}
	out := []string{move, "1-8 section"}
	out = append(out, keys...)
	return append(out, "/ commands", "? help", "q quit")
}

// sectionKeys are the action keys the footer names for a section.
func (m Model) sectionKeys() []string {
	switch m.section {
	case secOverview:
		return []string{"enter go", "c check"}
	case secRoutes:
		return []string{"a add", "e edit", "x remove", "c check"}
	case secApps:
		return []string{"u up", "b rebuild", "l logs", "x unlink"}
	case secPools:
		return []string{"a member", "x remove"}
	case secCerts:
		return []string{"a add", "u renew", "x remove"}
	case secDNS:
		return []string{"a add", "e edit", "u verify", "x remove"}
	case secEdge:
		return []string{"u up", "l logs", "r reload"}
	case secDoctor:
		return []string{"d run again"}
	}
	return nil
}

func (m Model) footer(w int, L layout) string {
	st := m.theme.st
	if m.barOn && m.barErr != "" {
		return st.err.S(m.theme.Truncate(m.barErr, w))
	}
	hints := m.hints()
	right := ""
	switch {
	case m.toast.text != "" && !L.wideToast:
		right = m.toastText()
	case m.status != "" && m.statusErr:
		right = st.err.S(m.status)
	case m.status != "":
		right = st.text.S(m.status)
	}
	room := w
	if right != "" {
		room = w - min(ansi.StringWidth(right), w/2) - 2
	}
	// Drop hints from the middle until they fit; "? help" always stays.
	help := strings.Join(hints, " "+m.dot()+" ")
	for len(hints) > 2 && ansi.StringWidth(help) > room {
		hints = append(hints[:len(hints)-3], hints[len(hints)-2:]...)
		help = strings.Join(hints, " "+m.dot()+" ")
	}
	if ansi.StringWidth(help) > room {
		help = "? help"
		if m.mode != modeList || m.barOn {
			help = "esc back"
		}
	}
	if right == "" {
		return st.muted.S(m.theme.Truncate(help, w))
	}
	hw := ansi.StringWidth(help)
	if w-hw-2 < 8 {
		return m.theme.Truncate(right, w)
	}
	right = m.theme.Truncate(right, w-hw-2)
	return st.muted.S(help) + strings.Repeat(" ", w-hw-ansi.StringWidth(right)) + right
}
