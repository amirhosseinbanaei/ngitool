package tui

import (
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// The command bar: "/" or ":" opens it on a command; any other key that is
// not a shortcut opens it as a live filter of the current list.

type command struct{ name, args, desc string }

// commandList is every command in the order the popup lists them.
func commandList() []command {
	return []command{
		{"overview", "", "section 1: counts, front door, problems"},
		{"routes", "", "section 2: every route with its health"},
		{"apps", "", "section 3: linked compose projects"},
		{"pools", "", "section 4: pools and members"},
		{"certs", "", "section 5: certificates and days left"},
		{"dns", "", "section 6: domains and the DNS each is on"},
		{"edge", "", "section 7: edge stacks and every nginx"},
		{"doctor", "", "section 8: run every check"},
		{"check", "", "probe every route now"},
		{"add", "", "add here: route, app link, member, cert, domain"},
		{"edit", "", "edit the selection"},
		{"rm", "", "remove the selection (asks first)"},
		{"up", "", "app up / edge up / route enable"},
		{"restart", "", "restart the selected app"},
		{"rebuild", "[--no-cache]", "rebuild the selected app"},
		{"logs", "", "follow the selected app's or edge's logs"},
		{"fix", "", "put the selected app back on its network"},
		{"inline", "", "move the selected app's old override into its compose file"},
		{"enable", "", "serve the selected route again"},
		{"disable", "", "stop serving the selected route"},
		{"www", "[serve|redirect|off]", "www.<host> of the selected route's site"},
		{"renew", "", "renew the selected certificate"},
		{"lookup", "", "look up every domain's name servers now"},
		{"reload", "", "nginx -t, then reload (the selection's instance)"},
		{"scan", "", "scan for nginx now"},
		{"run", "<ngitool args>", "run any ngitool command"},
		{"menu", "", "the classic menu"},
		{"theme", "[" + strings.Join(ui.Themes(), "|") + "]", "switch theme; alone, the next one"},
		{"filter", "<text>", "filter the list; empty clears it"},
		{"copy", "", "copy the selected host or name"},
		{"refresh", "", "refresh everything now"},
		{"help", "", "keys and commands"},
		{"quit", "", "leave the dashboard"},
	}
}

// matchCommands lists the commands for q: prefix matches first, then
// subsequence matches, each in table order.
func matchCommands(q string) []command {
	q = strings.ToLower(q)
	var prefix, fuzzy []command
	for _, c := range commandList() {
		switch {
		case strings.HasPrefix(c.name, q):
			prefix = append(prefix, c)
		case subsequence(q, c.name):
			fuzzy = append(fuzzy, c)
		}
	}
	return append(prefix, fuzzy...)
}

func subsequence(q, s string) bool {
	i := 0
	rs := []rune(q)
	for _, r := range s {
		if i < len(rs) && r == rs[i] {
			i++
		}
	}
	return i == len(rs)
}

// splitArgs splits on spaces; '…' and "…" group words.
func splitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	in := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c", quote)
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

type parsed struct {
	cmd    command
	rest   string
	filter string // the line names no command: filter by it
}

// parseCommand resolves "/…": an exact name, else the popup's selection
// when there are no arguments, else the one command the name begins.
func parseCommand(line string, sel int) (parsed, error) {
	body := strings.TrimPrefix(line, "/")
	name, rest, _ := strings.Cut(strings.TrimLeft(body, " "), " ")
	rest = strings.TrimSpace(rest)
	name = strings.ToLower(name)
	for _, c := range commandList() {
		if c.name == name {
			return parsed{cmd: c, rest: rest}, nil
		}
	}
	matches := matchCommands(name)
	if rest == "" {
		if len(matches) > 0 {
			return parsed{cmd: matches[max(0, min(sel, len(matches)-1))]}, nil
		}
		if name != "" {
			return parsed{filter: name}, nil
		}
		return parsed{}, errors.New("type a command; tab completes")
	}
	var prefix []command
	for _, c := range matches {
		if strings.HasPrefix(c.name, name) {
			prefix = append(prefix, c)
		}
	}
	if len(prefix) == 1 {
		return parsed{cmd: prefix[0], rest: rest}, nil
	}
	return parsed{}, fmt.Errorf("unknown command /%s", name)
}

func (m Model) newBar() textinput.Model {
	in := m.newInput("", "")
	in.SetWidth(max(8, m.width-8))
	return in
}

func (m Model) barCommand() bool { return strings.HasPrefix(m.bar.Value(), "/") }

func (m Model) openBar(text string) (tea.Model, tea.Cmd) {
	m.bar = m.newBar()
	m.bar.SetValue(text)
	m.bar.CursorEnd()
	m.barOn, m.barErr, m.barSel, m.barOff = true, "", 0, 0
	cmd := m.bar.Focus()
	m.barChanged()
	return m, cmd
}

func (m *Model) closeBar() {
	m.bar.Blur()
	m.barOn, m.barErr = false, ""
}

// barChanged follows the bar: a filter updates the list as it is typed.
func (m *Model) barChanged() {
	if m.barCommand() {
		return
	}
	if v := m.bar.Value(); v != m.filter[m.section] {
		m.filter[m.section] = v
		m.buildRows()
	}
}

func (m Model) barKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if !m.barCommand() && m.filter[m.section] != "" {
			m.filter[m.section] = ""
			m.buildRows()
		}
		m.closeBar()
		return m, nil
	case "enter":
		if !m.barCommand() {
			m.closeBar()
			return m, nil
		}
		return m.runLine(m.bar.Value())
	case "tab":
		if m.barCommand() {
			q, _, args := strings.Cut(strings.TrimPrefix(m.bar.Value(), "/"), " ")
			if ms := matchCommands(q); !args && len(ms) > 0 {
				c := ms[max(0, min(m.barSel, len(ms)-1))]
				v := "/" + c.name
				if c.args != "" {
					v += " "
				}
				m.bar.SetValue(v)
				m.bar.CursorEnd()
				m.barSel, m.barErr = 0, ""
			}
		}
		return m, nil
	case "up", "down", "ctrl+p", "ctrl+n":
		up := msg.String() == "up" || msg.String() == "ctrl+p"
		if m.barCommand() {
			if n := len(m.popupMatches()); n > 0 {
				d := 1
				if up {
					d = n - 1
				}
				m.barSel = (m.barSel + d) % n
			}
			return m, nil
		}
		if up {
			m.move(-1)
		} else {
			m.move(1)
		}
		return m, nil
	}
	before := m.bar.Value()
	var cmd tea.Cmd
	m.bar, cmd = m.bar.Update(msg)
	if m.bar.Value() != before {
		m.barErr, m.barSel, m.barOff = "", 0, 0
		m.barChanged()
	}
	if m.bar.Value() == "" {
		m.closeBar()
	}
	return m, cmd
}

func (m Model) popupMatches() []command {
	q, _, args := strings.Cut(strings.TrimPrefix(m.bar.Value(), "/"), " ")
	if args {
		p, err := parseCommand(m.bar.Value(), 0)
		if err != nil || p.filter != "" {
			return nil
		}
		return []command{p.cmd}
	}
	return matchCommands(q)
}

// popupLines is the command popup: up to 8 rows right above the bar.
func (m Model) popupLines(L layout) []string {
	if !m.barOn || !m.barCommand() {
		return nil
	}
	st := m.theme.st
	rows := min(8, L.body.h+L.tabs.h-2)
	if rows < 1 {
		return nil
	}
	w := L.body.w
	iw := w - 2
	ms := m.popupMatches()
	var lines []string
	foot := ""
	if len(ms) == 0 {
		q, _, _ := strings.Cut(strings.TrimPrefix(m.bar.Value(), "/"), " ")
		hint := "no command matches"
		if q != "" && !strings.Contains(m.bar.Value(), " ") {
			hint += " " + m.dot() + " enter filters by " + q
		}
		lines = []string{" " + st.muted.S(hint)}
	} else {
		sel := max(0, min(m.barSel, len(ms)-1))
		off := 0
		if sel >= rows {
			off = sel - rows + 1
		}
		usageW := 0
		for _, c := range ms {
			usageW = max(usageW, ansi.StringWidth(usage(c)))
		}
		usageW = min(usageW, max(8, (iw-3)/2))
		for i := off; i < len(ms) && i < off+rows; i++ {
			c := ms[i]
			np := st.text
			if i == sel {
				np = st.accentBold
			}
			name := np.S("/"+c.name) + st.muted.S(strings.TrimPrefix(usage(c), "/"+c.name))
			if ansi.StringWidth(usage(c)) > usageW {
				name = m.theme.Truncate(name, usageW)
			}
			line := " " + m.theme.Pad(name, usageW) + "  " + st.muted.S(c.desc)
			if i == sel {
				line = st.accent.S(m.theme.sym("▌", ">")) + m.theme.Pad(line, iw-1)
				line = st.onSurface(line)
			} else {
				line = " " + line
			}
			lines = append(lines, line)
		}
		if len(ms) > rows {
			foot = st.muted.S(fmt.Sprintf("%d/%d", sel+1, len(ms)))
		}
	}
	return m.panel(m.titleText("Commands", true), foot, w, len(lines)+2, true, lines)
}

func usage(c command) string {
	if c.args == "" {
		return "/" + c.name
	}
	return "/" + c.name + " " + c.args
}

// runLine runs a line from the bar; an error stays under it.
func (m Model) runLine(line string) (tea.Model, tea.Cmd) {
	p, err := parseCommand(line, m.barSel)
	if err == nil {
		var next Model
		var cmd tea.Cmd
		next, cmd, err = m.run(p)
		if err == nil {
			return next, cmd
		}
	}
	m.barErr = err.Error()
	return m, nil
}

// run executes a parsed command.
func (m Model) run(p parsed) (Model, tea.Cmd, error) {
	if p.filter != "" {
		m.closeBar()
		m.filter[m.section] = p.filter
		m.buildRows()
		return m, nil, nil
	}
	for i, n := range sectionCmds {
		if p.cmd.name == n {
			m.closeBar()
			if section(i) == secDoctor {
				next, cmd := m.runDoctor()
				return next.(Model), cmd, nil
			}
			m.setSection(section(i))
			return m, nil, nil
		}
	}
	keyed := map[string]string{"add": "a", "edit": "e", "rm": "x", "up": "u", "logs": "l", "reload": "r"}
	if k, ok := keyed[p.cmd.name]; ok {
		act, why := m.actionFor(k)
		if why != "" {
			return m, nil, errors.New(why)
		}
		m.closeBar()
		next, cmd := m.launch(act)
		return next.(Model), cmd, nil
	}
	appAct := func(verb string, extra ...string) (Model, tea.Cmd, error) {
		it := m.selected()
		if m.section != secApps || it == nil {
			return m, nil, errors.New("select an app first (3 opens Apps)")
		}
		m.closeBar()
		next, cmd := m.launch(action{args: append([]string{"app", verb, it.key}, extra...), write: true})
		return next.(Model), cmd, nil
	}
	routeAct := func(verb string) (Model, tea.Cmd, error) {
		it := m.selected()
		if m.section != secRoutes || it == nil {
			return m, nil, errors.New("select a route first (2 opens Routes)")
		}
		m.closeBar()
		next, cmd := m.launch(action{args: []string{"route", verb, it.key}, write: true})
		return next.(Model), cmd, nil
	}
	switch p.cmd.name {
	case "check":
		m.closeBar()
		next, cmd := m.checkRoutes()
		return next.(Model), cmd, nil
	case "restart", "fix", "inline":
		return appAct(p.cmd.name)
	case "rebuild":
		switch p.rest {
		case "":
			act, why := m.actionFor("b")
			if why != "" {
				return m, nil, errors.New(why)
			}
			m.closeBar()
			next, cmd := m.launch(act)
			return next.(Model), cmd, nil
		case "--no-cache":
			return appAct("rebuild", "--no-cache")
		}
		return m, nil, fmt.Errorf("unknown option %s; /rebuild [--no-cache]", p.rest)
	case "enable", "disable":
		return routeAct(p.cmd.name)
	case "www":
		it := m.selected()
		if m.section != secRoutes || it == nil {
			return m, nil, errors.New("select a route first (2 opens Routes)")
		}
		r := m.route(it.key)
		if r == nil {
			return m, nil, errors.New("select a route first (2 opens Routes)")
		}
		args := []string{"route", "www", r.Host}
		if p.rest != "" {
			switch p.rest {
			case "serve", "redirect", "off":
			default:
				return m, nil, fmt.Errorf("unknown mode %s; /www [serve|redirect|off]", p.rest)
			}
			args = append(args, p.rest)
		}
		m.closeBar()
		next, cmd := m.launch(action{args: args, write: true})
		return next.(Model), cmd, nil
	case "renew":
		it := m.selected()
		args := []string{"cert", "renew"}
		if m.section == secCerts && it != nil {
			_, name, _ := strings.Cut(it.key, "|")
			args = append(args, name)
		}
		m.closeBar()
		next, cmd := m.launch(action{args: args, write: true})
		return next.(Model), cmd, nil
	case "lookup":
		m.closeBar()
		return m, tea.Batch(m.startLoad(loadDNS, Refresh{DNS: true}), m.showToast("looking up name servers", toastInfo)), nil
	case "scan":
		m.closeBar()
		return m, tea.Batch(m.startLoad(loadScan, Refresh{Scan: true, Fresh: true}), m.showToast("scanning", toastInfo)), nil
	case "run":
		args, err := splitArgs(p.rest)
		if err != nil {
			return m, nil, err
		}
		if len(args) == 0 {
			return m, nil, errors.New("/run <ngitool args>, for example /run route ls")
		}
		if args[0] == "ngitool" || args[0] == "ngt" {
			args = args[1:]
		}
		m.closeBar()
		return m, m.exec(args), nil
	case "menu":
		m.closeBar()
		return m, m.exec([]string{"menu"}), nil
	case "theme":
		name := p.rest
		if name == "" {
			name = m.nextTheme()
		} else if !ui.ValidTheme(name) {
			return m, nil, fmt.Errorf("unknown theme %q; one of %s", name, strings.Join(ui.Themes(), " "))
		}
		m.closeBar()
		return m, m.setTheme(name), nil
	case "filter":
		m.closeBar()
		m.filter[m.section] = p.rest
		m.buildRows()
		return m, nil, nil
	case "copy":
		m.closeBar()
		next, cmd := m.copySelected()
		return next.(Model), cmd, nil
	case "refresh":
		m.closeBar()
		return m, m.refreshAll(), nil
	case "help":
		m.closeBar()
		m.mode, m.helpOff = modeHelp, 0
		return m, nil, nil
	case "quit":
		return m, tea.Quit, nil
	}
	return m, nil, fmt.Errorf("unknown command /%s", p.cmd.name)
}
