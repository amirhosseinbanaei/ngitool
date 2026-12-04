package tui

import (
	"fmt"
	"strings"
)

// Modals are centred panels over the screen: help, the destructive confirm
// and the rebuild choice. Each has a bold title, its body, a muted hint, an
// Accent border and a Surface background once the background is known.

func (m Model) modalWidth() int {
	if m.width < narrowWidth {
		return max(10, m.width-2)
	}
	return min(64, m.width-4)
}

func (m Model) modalMaxH() int {
	if m.height <= 12 {
		return max(3, m.height)
	}
	return m.height - 2
}

// modalBox frames title, body and hint; when it does not fit, the blank
// lines go first, then the body is cut.
func (m Model) modalBox(title string, body []string, hint, foot string) []string {
	st := m.theme.st
	mw := m.modalWidth()
	maxH := m.modalMaxH()
	if m.theme.ASCII {
		hint = strings.NewReplacer("←→", "hl", "↑↓", "jk").Replace(hint)
	}
	gap := len(body)+6 <= maxH
	if !gap && len(body)+4 > maxH {
		body = body[:max(0, maxH-4)]
	}
	lines := []string{" " + st.bold.S(title)}
	if gap {
		lines = append(lines, "")
	}
	for _, l := range body {
		lines = append(lines, " "+l)
	}
	if gap {
		lines = append(lines, "")
	}
	lines = append(lines, " "+st.muted.S(hint))
	for i, l := range lines {
		lines[i] = st.onSurface(m.theme.Pad(l, mw-2))
	}
	return m.panel("", foot, mw, len(lines)+2, true, lines)
}

func (m Model) modalLines() []string {
	switch m.mode {
	case modeConfirm:
		return m.confirmModal()
	case modeRebuild:
		return m.rebuildModal()
	case modeHelp:
		return m.helpModal()
	}
	return nil
}

// button is "[ label ]", reversed when focused.
func (m Model) button(label string, focused bool, normal, active paint) string {
	text := "[ " + label + " ]"
	if focused {
		return active.S(text)
	}
	return normal.S(text)
}

func (m Model) confirmModal() []string {
	st := m.theme.st
	cw := m.modalWidth() - 4
	var body []string
	for i, l := range m.confirm.body {
		p := st.text
		if i > 0 {
			p = st.muted
		}
		body = m.wrapLines(body, l, cw, "", p)
	}
	body = append(body, "", st.muted.S("runs: ngitool "+strings.Join(m.confirm.args, " ")), "",
		m.button("No", !m.confirm.yes, st.text, st.pill)+"  "+m.button("Yes, go on", m.confirm.yes, st.danger, st.dangerRev))
	return m.modalBox(m.confirm.title, body, "←→ choose "+m.dot()+" enter confirm "+m.dot()+" esc cancel", "")
}

func (m Model) rebuildModal() []string {
	st := m.theme.st
	cw := m.modalWidth() - 4
	body := m.wrapLines(nil, "Rebuild "+m.rebuild+" without the build cache?", cw, "", st.text)
	body = m.wrapLines(body, "--no-cache builds every layer again, then prunes dangling build cache (docker builder prune -f).", cw, "", st.muted)
	body = append(body, "",
		m.button("No, use the cache", !m.rebuildN, st.text, st.pill)+"  "+m.button("Yes, --no-cache", m.rebuildN, st.text, st.pill))
	return m.modalBox("Rebuild "+m.rebuild, body, "←→ choose "+m.dot()+" enter rebuild "+m.dot()+" esc cancel", "")
}

// helpGroups is the help table.
func (m Model) helpGroups() [][]string {
	move := m.theme.sym("↑↓ jk", "jk")
	cmds := []string{"Commands", "/ or :", "open the command bar", "typing", "filter the list; esc clears"}
	for _, c := range commandList() {
		cmds = append(cmds, "/"+c.name, c.desc)
	}
	return [][]string{
		{"Navigate", move, "move, or scroll the focused panel", "pgup pgdn", "a page", "home end G", "first, last",
			"1-8", "Overview Routes Apps Pools Certs DNS Edge Doctor", m.theme.sym("tab ←→", "tab"), "focus detail, or next section",
			"enter", "open; on Overview, go to the problem", "esc", "back, or clear the filter"},
		{"Act (runs ngitool)", "a", "add: route, app link, member, cert, DNS account", "e", "edit the selection",
			"x", "remove the selection (asks first, default No)", "u", "app up, edge up, cert renew, verify",
			"b", "rebuild the app (asks about --no-cache)", "l", "follow logs (Ctrl-C returns)", "r", "nginx -t, then reload"},
		{"Watch", "c", "check every route now", "d", "run doctor", "R", "refresh now", "y", "copy the host or name",
			"t", "next theme (saved per user)", "?", "this help", "q", "quit"},
		cmds,
	}
}

func (m Model) helpModal() []string {
	st := m.theme.st
	cw := m.modalWidth() - 4
	var lines []string
	if m.opts.ReadOnly {
		lines = m.wrapLines(lines, m.readOnly("")+"; c, a, e, x, u, b and r are off.", cw, "", st.warn)
		lines = append(lines, "")
	}
	for gi, g := range m.helpGroups() {
		if gi > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, st.accentBold.S(g[0]))
		for i := 1; i+1 < len(g); i += 2 {
			lines = append(lines, st.key.S(fmt.Sprintf("  %-11s", g[i]))+st.muted.S(m.theme.Truncate(g[i+1], max(1, cw-13))))
		}
	}
	lines = append(lines, "", st.accentBold.S("Symbols"),
		"  "+m.healthSym(Health{State: HealthUp})+" up  "+m.healthSym(Health{State: HealthDown})+" down  "+
			m.healthSym(Health{State: HealthStale})+" stale  "+m.healthSym(Health{State: HealthNone})+" not checked",
		"  "+m.appSym("ok")+" on its network  "+m.appSym("lines missing")+" lines missing  "+m.appSym("detached")+" detached")
	room := max(1, min(m.modalMaxH(), 44)-6)
	off := max(0, min(m.helpOff, len(lines)-room))
	end := min(len(lines), off+room)
	foot := ""
	if len(lines) > room {
		foot = st.muted.S(fmt.Sprintf("%d/%d", end, len(lines)))
	}
	return m.modalBox("Help", lines[off:end], "↑↓ scroll "+m.dot()+" any key closes", foot)
}
