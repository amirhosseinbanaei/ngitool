package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// section is one of the dashboard's eight views, switched with 1-8.
type section int

const (
	secOverview section = iota
	secRoutes
	secApps
	secPools
	secCerts
	secDNS
	secEdge
	secDoctor
	sectionCount
)

var sectionTitles = [sectionCount]string{"Overview", "Routes", "Apps", "Pools", "Certificates", "DNS", "Edge & instances", "Doctor"}
var sectionShort = [sectionCount]string{"Overview", "Routes", "Apps", "Pools", "Certs", "DNS", "Edge", "Doctor"}
var sectionCmds = [sectionCount]string{"overview", "routes", "apps", "pools", "certs", "dns", "edge", "doctor"}

// item is one list row of a section.
type item struct {
	key    string // stable across refreshes: the selection follows it
	search string // what a filter matches
	copy   string // what y copies
	pulse  string // the pulse key (route:<id>, app:<name>)
	// jump is where Enter on an Overview problem goes.
	jump   string
	jumpTo section
	line   func(m Model, w int) string   // the row's content, w cells
	detail func(m Model, w int) []string // the detail panel's lines
	title  string                        // the detail panel's title
}

// sectionRows builds a section's rows from the data, unfiltered.
func (m Model) sectionRows(s section) []item {
	d := m.data
	if d == nil {
		return nil
	}
	var out []item
	switch s {
	case secOverview:
		for _, p := range m.problems() {
			out = append(out, item{key: p.Section + "|" + p.Key + "|" + p.Text, search: p.Text + " " + p.Code, copy: p.Fix,
				jump: p.Key, jumpTo: sectionOf(p.Section), title: "Overview",
				line:   func(m Model, w int) string { return m.problemLine(p, w) },
				detail: func(m Model, w int) []string { return m.problemDetail(p, w) }})
		}
	case secRoutes:
		for _, r := range d.Routes {
			out = append(out, item{key: r.ID, search: strings.Join([]string{r.ID, r.Instance, r.Pool, r.Target, r.Cert, r.App, r.Health.State}, " "),
				copy: r.Host, pulse: "route:" + r.ID, title: r.ID,
				line:   func(m Model, w int) string { return m.routeLine(r, w) },
				detail: func(m Model, w int) []string { return m.routeDetail(r, w) }})
		}
	case secApps:
		for _, a := range d.Apps {
			out = append(out, item{key: a.Name, search: strings.Join([]string{a.Name, a.Project, a.Dir, a.Status}, " "),
				copy: a.Name, pulse: "app:" + a.Name, title: "App " + a.Name,
				line:   func(m Model, w int) string { return m.appLine(a, w) },
				detail: func(m Model, w int) []string { return m.appDetail(a, w) }})
		}
	case secPools:
		for _, p := range d.Pools {
			out = append(out, item{key: p.Name, search: strings.Join([]string{p.Name, p.Instance, p.Method, strings.Join(p.Routes, " ")}, " "),
				copy: p.Name, title: "Pool " + p.Name,
				line:   func(m Model, w int) string { return m.poolLine(p, w) },
				detail: func(m Model, w int) []string { return m.poolDetail(p, w) }})
		}
	case secCerts:
		certs := append([]Cert(nil), d.Certs...)
		sort.SliceStable(certs, func(i, j int) bool { return certs[i].Zone != "" && certs[j].Zone == "" })
		for _, c := range certs {
			out = append(out, item{key: c.Instance + "|" + c.Name, search: strings.Join(append([]string{c.Name, c.Kind, c.Zone, c.Issuer}, c.Names...), " "),
				copy: c.Name, title: "Certificate " + c.Name,
				line:   func(m Model, w int) string { return m.certLine(c, w) },
				detail: func(m Model, w int) []string { return m.certDetail(c, w) }})
		}
	case secDNS:
		for _, dm := range d.Domains {
			out = append(out, item{key: dm.Name, search: strings.Join(append([]string{dm.Name, dm.DNS, dm.Detected, dm.Status}, dm.NS...), " "),
				copy: dm.Name, title: "Domain " + dm.Name,
				line:   func(m Model, w int) string { return m.domainLine(dm, w) },
				detail: func(m Model, w int) []string { return m.domainDetail(dm, w) }})
		}
	case secEdge:
		seen := map[string]bool{}
		for _, in := range d.Instances {
			if in.Edge != "" {
				seen[in.Edge] = true
			}
			out = append(out, item{key: "i|" + in.ID, search: strings.Join([]string{in.ID, in.Kind, in.State, in.Version, in.Managed}, " "),
				copy: in.ID, title: in.ID,
				line:   func(m Model, w int) string { return m.instanceLine(in, w) },
				detail: func(m Model, w int) []string { return m.instanceDetail(in, w) }})
		}
		for _, e := range d.Edges {
			if seen[e.Dir] {
				continue
			}
			out = append(out, item{key: "e|" + e.Dir, search: e.Dir + " " + e.Project + " edge", copy: e.Dir, title: "Edge stack",
				line:   func(m Model, w int) string { return m.edgeLine(e, w) },
				detail: func(m Model, w int) []string { return m.edgeDetail(e, w) }})
		}
	case secDoctor:
		for i, c := range m.checks {
			out = append(out, item{key: c.Group + "|" + c.Label, search: c.Group + " " + c.Label + " " + c.Detail, copy: c.Fix, title: c.Label,
				line:   func(m Model, w int) string { return m.checkLine(c, w) },
				detail: func(m Model, w int) []string { return m.checkDetail(i, w) }})
		}
	}
	return out
}

func sectionOf(name string) section {
	for i, n := range sectionCmds {
		if n == name {
			return section(i)
		}
	}
	return secOverview
}

// ── symbols ──────────────────────────────────────────────────────────────────

// healthSym is a route or member's health as a coloured symbol (never colour
// alone: the symbols differ).
func (m Model) healthSym(h Health) string {
	st, t := m.theme.st, m.theme
	switch h.State {
	case HealthUp:
		return st.ok.S(t.sym("●", "*"))
	case HealthDown:
		return st.err.S(t.sym("✖", "x"))
	case HealthStale:
		return st.warn.S(t.sym("◍", "~"))
	case HealthOff:
		return st.muted.S(t.sym("–", "-"))
	}
	return st.muted.S(t.sym("○", "o"))
}

// healthWord is the health in words: "up 12ms", "down 502", "stale 3d".
func (m Model) healthWord(h Health) string {
	st := m.theme.st
	switch h.State {
	case HealthUp:
		s := "up"
		if h.Took > 0 {
			s += " " + msText(h.Took)
		}
		return st.ok.S(s)
	case HealthDown:
		s := "down"
		if h.Status > 0 {
			s += " " + strconv.Itoa(h.Status)
		}
		return st.err.S(s)
	case HealthStale:
		return st.warn.S("stale")
	case HealthSkipped:
		return st.muted.S("not probed")
	case HealthOff:
		return st.muted.S("disabled")
	}
	return st.muted.S("not checked")
}

func msText(d time.Duration) string {
	if d < time.Second {
		return strconv.Itoa(int(d.Milliseconds())) + "ms"
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// appSym is an app's network chip (docs/ux.md section 11).
func (m Model) appSym(status string) string {
	st, t := m.theme.st, m.theme
	switch status {
	case "ok":
		return st.ok.S(t.sym("✔", "+"))
	case "detached", "missing":
		return st.err.S(t.sym("✖", "x"))
	case "lines missing":
		return st.warn.S("!")
	case "stopped":
		return st.warn.S(t.sym("○", "o"))
	}
	return st.muted.S(t.sym("○", "o"))
}

func (m Model) appWord(status string) string {
	st := m.theme.st
	switch status {
	case "ok":
		return st.ok.S("ok")
	case "detached", "missing":
		return st.err.S(status)
	case "lines missing", "stopped":
		return st.warn.S(status)
	}
	return st.muted.S(status)
}

func (m Model) checkSym(status string) string {
	st, t := m.theme.st, m.theme
	switch status {
	case "ok":
		return st.ok.S(t.sym("✔", "+"))
	case "warn":
		return st.warn.S("!")
	case "fail":
		return st.err.S(t.sym("✖", "x"))
	}
	return st.muted.S(t.sym("○", "o"))
}

func (m Model) levelSym(level string) string {
	switch level {
	case LevelError:
		return m.checkSym("fail")
	case LevelWarn:
		return m.checkSym("warn")
	}
	return m.theme.st.accent.S(m.theme.sym("ℹ", "i"))
}

// stateDot is a container or instance state (docs/ux.md section 9).
func (m Model) stateDot(state string) string {
	st, t := m.theme.st, m.theme
	switch state {
	case "running":
		return st.ok.S(t.sym("●", "*"))
	case "", "defined":
		return st.muted.S(t.sym("○", "o"))
	}
	return st.warn.S(t.sym("●", "*"))
}

func (m Model) kindIcon(kind string) string {
	switch kind {
	case "edge":
		return m.theme.sym("◆", "E")
	case "host":
		return m.theme.sym("⌂", "H")
	case "compose":
		return m.theme.sym("◫", "C")
	}
	return m.theme.sym("▣", "D")
}

// daysLeft is a certificate's expiry: Err when expired or under 14 days,
// Warn under 21, OK otherwise.
func (m Model) daysLeft(c Cert) string {
	st := m.theme.st
	if c.Err != "" {
		return st.err.S(m.theme.sym("✖ ", "x ") + "file missing")
	}
	if c.NotAfter.IsZero() {
		return st.muted.S("unknown")
	}
	d := int(c.NotAfter.Sub(m.opts.Now()).Hours() / 24)
	switch {
	case d < 0:
		return st.err.S(fmt.Sprintf("expired %dd ago", -d))
	case d < 14:
		return st.err.S(fmt.Sprintf("%dd left", d))
	case d < 21:
		return st.warn.S(fmt.Sprintf("%dd left", d))
	case d >= 730:
		return st.ok.S(fmt.Sprintf("%d years left", d/365))
	}
	return st.ok.S(fmt.Sprintf("%dd left", d))
}

func (m Model) domainSym(status string) string {
	switch status {
	case DomainOK:
		return m.checkSym("ok")
	case DomainWarn:
		return m.checkSym("warn")
	}
	return m.theme.st.muted.S(m.theme.sym("○", "o"))
}

// ── row lines ────────────────────────────────────────────────────────────────

// cols lays out a row: a symbol, a name column, a muted middle and a right
// part, cut to w cells. The middle goes first when it does not fit.
func (m Model) cols(sym, name, middle, right string, w int) string {
	t := m.theme
	rw := ansi.StringWidth(right)
	nameW := ansi.StringWidth(name)
	room := w - 2
	if rw > 0 {
		room -= rw + 1
	}
	if room < 6 {
		right, rw = "", 0
		room = w - 2
	}
	// The name keeps its width while the middle still gets 10 cells.
	nw := nameW
	if nameW > room-10 {
		nw = min(nameW, max(room*55/100, min(room, 18)))
	}
	if middle == "" || room-nw < 6 {
		nw = min(nameW, room)
	}
	line := sym + " " + t.Pad(name, nw)
	if middle != "" && room-nw >= 6 {
		line += " " + t.st.muted.S(t.Pad(middle, room-nw-1))
	} else {
		line = t.Pad(line, room+2)
	}
	if rw > 0 {
		line += " " + right
	}
	return t.Pad(line, w)
}

func (m Model) routeLine(r Route, w int) string {
	st := m.theme.st
	name := st.text.S(r.ID)
	if m.pulseOn("route:"+r.ID, m.opts.Now()) {
		name = st.errBold.S(r.ID)
	} else if !r.Enabled {
		name = st.muted.S(r.ID)
	}
	h := r.Health
	if !r.Enabled {
		h = Health{State: HealthOff}
	}
	return m.cols(m.healthSym(h), name, m.arrow()+" "+r.Target, m.healthWord(h), w)
}

func (m Model) arrow() string { return m.theme.sym("→", "->") }

func (m Model) appLine(a App, w int) string {
	st := m.theme.st
	name := st.text.S(a.Name)
	if m.pulseOn("app:"+a.Name, m.opts.Now()) {
		name = st.errBold.S(a.Name)
	}
	mid := fmt.Sprintf("%d/%d up", a.Up, a.Total)
	if len(a.Routes) > 0 {
		mid += " " + m.dot() + " " + plural(len(a.Routes), "route")
	}
	return m.cols(m.appSym(a.Status), name, mid, m.appWord(a.Status), w)
}

// poolHealth counts members by health: "2 up · 1 down".
func (m Model) poolHealth(ms []Member) (string, Health) {
	up, down, none := 0, 0, 0
	for _, mb := range ms {
		switch mb.Health.State {
		case HealthUp:
			up++
		case HealthDown:
			down++
		default:
			none++
		}
	}
	st := m.theme.st
	var parts []string
	worst := Health{State: HealthNone}
	if up > 0 {
		parts = append(parts, st.ok.S(fmt.Sprintf("%d up", up)))
		worst.State = HealthUp
	}
	if down > 0 {
		parts = append(parts, st.err.S(fmt.Sprintf("%d down", down)))
		worst.State = HealthDown
	}
	if none > 0 && up+down == 0 {
		parts = append(parts, st.muted.S("not checked"))
	}
	return strings.Join(parts, st.muted.S(" "+m.dot()+" ")), worst
}

func (m Model) poolLine(p Pool, w int) string {
	right, worst := m.poolHealth(p.Members)
	mid := plural(len(p.Members), "member") + " " + m.dot() + " " + p.Method
	if p.Static {
		mid = "static files"
	}
	return m.cols(m.healthSym(worst), m.theme.st.text.S(p.Name), mid, right, w)
}

func (m Model) certLine(c Cert, w int) string {
	st := m.theme.st
	name := st.text.S(c.Name)
	mid := strings.Join(c.Names, " ")
	sym := st.ok.S(m.theme.sym("◈", "#"))
	if c.Zone != "" {
		mid = "zone " + c.Trust + " " + m.dot() + " " + mid
		sym = st.accent.S(m.theme.sym("◈", "#"))
	}
	if c.Err != "" {
		sym = st.err.S(m.theme.sym("✖", "x"))
	}
	return m.cols(sym, name, mid, m.daysLeft(c), w)
}

func (m Model) domainLine(dm Domain, w int) string {
	st := m.theme.st
	mid := st.warn.S("DNS not recorded")
	if dm.DNS != "" {
		mid = dm.DNS
	}
	mid += " " + m.dot() + " " + plural(len(dm.Routes), "route")
	right := st.muted.S("not looked up")
	switch {
	case dm.Err != "":
		right = st.muted.S("lookup failed")
	case dm.Status == DomainOK:
		right = st.ok.S("NS agree")
	case dm.Status == DomainWarn && dm.DNS == "":
		right = st.warn.S("NS: " + dm.Detected)
	case dm.Status == DomainWarn:
		right = st.warn.S("NS say " + dm.Detected)
	}
	return m.cols(m.domainSym(dm.Status), st.text.S(dm.Name), mid, right, w)
}

func (m Model) instanceLine(in Instance, w int) string {
	st := m.theme.st
	mid := in.Kind
	if in.Version != "" {
		mid += " " + m.dot() + " " + in.Version
	}
	right := ""
	switch {
	case in.FrontDoor:
		right = st.ok.S("front door")
	case in.Managed != "":
		right = st.warn.S(in.Managed)
	case in.Adopted:
		right = st.accent.S("adopted")
	}
	return m.cols(m.stateDot(in.State), st.text.S(m.kindIcon(in.Kind)+" "+in.ID), mid, right, w)
}

func (m Model) edgeLine(e Edge, w int) string {
	st := m.theme.st
	up := 0
	for _, s := range e.Services {
		if s.State == "running" {
			up++
		}
	}
	state := "stopped"
	if up > 0 {
		state = "running"
	}
	return m.cols(m.stateDot(state), st.text.S(m.kindIcon("edge")+" "+e.Dir), "edge stack "+e.Project, st.muted.S(fmt.Sprintf("%d/%d up", up, len(e.Services))), w)
}

func (m Model) checkLine(c Check, w int) string {
	return m.cols(m.checkSym(c.Status), m.theme.st.text.S(c.Label), c.Detail, "", w)
}

func (m Model) problemLine(p Problem, w int) string {
	return m.cols(m.levelSym(p.Level), m.theme.st.text.S(p.Text), "", "", w)
}

// ── details ──────────────────────────────────────────────────────────────────

// labelW is the label column of the detail grid.
const labelW = 11

// grid appends "Label      value" rows; with wrap a long value is wrapped
// under itself, else cut.
func (m Model) grid(out []string, w int, k, v string, wrap bool) []string {
	st := m.theme.st
	if v == "" {
		v = st.muted.S(m.theme.Dash())
	}
	if w < labelW+8 {
		return append(out, st.muted.S(k), "  "+m.theme.Truncate(v, max(1, w-2)))
	}
	label := st.muted.S(fmt.Sprintf("%-*s", labelW, k))
	vw := max(1, w-labelW)
	if ansi.StringWidth(v) <= vw || !wrap {
		return append(out, label+m.theme.Truncate(v, vw))
	}
	for i, l := range strings.Split(ansi.Wrap(v, vw, " /"), "\n") {
		if i == 0 {
			out = append(out, label+l)
		} else {
			out = append(out, strings.Repeat(" ", labelW)+l)
		}
	}
	return out
}

func (m Model) heading(out []string, s string) []string {
	return append(out, "", m.theme.st.accentBold.S(s))
}

// wrapLines wraps text to w cells with an indent.
func (m Model) wrapLines(out []string, text string, w int, indent string, p paint) []string {
	for _, l := range strings.Split(ansi.Wrap(text, max(4, w-ansi.StringWidth(indent)), " "), "\n") {
		out = append(out, indent+p.S(l))
	}
	return out
}

func (m Model) problemsBlock(out []string, ps []Problem, w int) []string {
	if len(ps) == 0 {
		return out
	}
	out = m.heading(out, "Problems")
	for _, p := range ps {
		text := p.Text
		if p.Code != "" && !strings.Contains(text, "("+p.Code+")") {
			text += " (" + p.Code + ")"
		}
		lines := strings.Split(ansi.Wrap(text, max(4, w-2), " "), "\n")
		for i, l := range lines {
			if i == 0 {
				out = append(out, m.levelSym(p.Level)+" "+l)
			} else {
				out = append(out, "  "+l)
			}
		}
		if p.Fix != "" {
			out = m.wrapLines(out, m.arrow()+" "+p.Fix, w, "  ", m.theme.st.key)
		}
	}
	return out
}

func (m Model) since(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return Age(m.opts.Now().Sub(t)) + " ago"
}

func (m Model) routeDetail(r Route, w int) []string {
	st := m.theme.st
	h := r.Health
	if !r.Enabled {
		h = Health{State: HealthOff}
	}
	head := m.healthSym(h) + " " + m.healthWord(h)
	if a := m.since(r.Health.At); a != "" && r.Enabled {
		head += st.muted.S(" " + m.dot() + " checked " + a)
	}
	out := []string{head}
	if r.Health.Detail != "" {
		out = m.wrapLines(out, r.Health.Detail, w, "", st.muted)
	}
	out = append(out, "")
	out = m.grid(out, w, "Instance", r.Instance, false)
	out = m.grid(out, w, "Pool", r.Pool+st.muted.S(" "+m.dot()+" "+r.Method), false)
	tls := st.muted.S("plain HTTP only")
	if r.Cert != "" {
		tls = r.Cert + st.muted.S(" "+m.dot()+" port 80 "+r.HTTP)
	}
	out = m.grid(out, w, "TLS", tls, false)
	dns := st.muted.S("your A record — NgiTool does not change DNS")
	switch r.DNS {
	case "proxied":
		dns = "proxied by Cloudflare" + st.muted.S(" (orange cloud)")
	case "dns-only":
		dns = "Cloudflare, DNS only" + st.muted.S(" (grey cloud)")
	}
	out = m.grid(out, w, "DNS", dns, false)
	switch {
	case r.WWW && r.WWWRedirect:
		out = m.grid(out, w, "www", "www."+r.Host+st.muted.S(" redirects to "+r.Host), false)
	case r.WWW:
		out = m.grid(out, w, "Also", "www."+r.Host, false)
	}
	if r.App != "" {
		out = m.grid(out, w, "App", r.App, false)
	}
	out = m.grid(out, w, "Config", r.Config, true)
	if len(r.Members) > 0 {
		out = m.heading(out, "Members")
		for _, mb := range r.Members {
			out = append(out, m.memberLine(mb, w))
		}
	}
	return m.problemsBlock(out, r.Problems, w)
}

func (m Model) memberLine(mb Member, w int) string {
	st := m.theme.st
	var flags []string
	if mb.Weight > 1 {
		flags = append(flags, "weight "+strconv.Itoa(mb.Weight))
	}
	if mb.Backup {
		flags = append(flags, "backup")
	}
	if mb.Down {
		flags = append(flags, "drained")
	}
	mid := strings.Join(flags, " "+m.dot()+" ")
	if mb.Health.Detail != "" && mb.Health.State == HealthDown {
		mid = strings.TrimSpace(mid + " " + mb.Health.Detail)
	}
	return m.cols(m.healthSym(mb.Health), st.text.S(mb.Label), mid, m.healthWord(mb.Health), w)
}

func (m Model) appDetail(a App, w int) []string {
	st := m.theme.st
	out := []string{m.appSym(a.Status) + " " + m.appWord(a.Status) + st.muted.S(fmt.Sprintf(" %s %d/%d up", m.dot(), a.Up, a.Total))}
	if a.Why != "" {
		out = m.wrapLines(out, a.Why, w, "", st.muted)
		if a.Status == "detached" || a.Status == "lines missing" {
			out = m.wrapLines(out, m.arrow()+" fix: ngitool app fix "+a.Name, w, "", st.key)
		}
	}
	if a.Note != "" {
		out = m.wrapLines(out, a.Note, w, "", st.muted)
	}
	out = append(out, "")
	out = m.grid(out, w, "Project", a.Project, false)
	out = m.grid(out, w, "Directory", a.Dir, true)
	for i, f := range a.Files {
		k := ""
		if i == 0 {
			k = "Files"
		}
		out = m.grid(out, w, k, strings.TrimPrefix(f, a.Dir+"/"), false)
	}
	if a.Override != "" {
		out = m.grid(out, w, "Override", a.Override, true)
		out = m.wrapLines(out, m.arrow()+" move it into the compose file: ngitool app inline "+a.Name, w, "", st.key)
	}
	if a.Last != "" {
		out = m.grid(out, w, "Last", a.Last+st.muted.S(" "+m.since(a.LastAt)), false)
	}
	if len(a.Services) > 0 {
		out = m.heading(out, "Services")
		for _, s := range a.Services {
			state := s.State
			if state == "" {
				state = "never started"
			}
			if s.Health != "" {
				state += " (" + s.Health + ")"
			}
			right := ""
			if s.OnProxy {
				right = st.ok.S("on proxy")
			}
			out = append(out, m.cols(m.stateDot(s.State), st.text.S(s.Name), state, right, w))
		}
	}
	if len(a.Attached) > 0 {
		out = m.heading(out, "Network lines")
		for _, at := range a.Attached {
			where := strings.TrimPrefix(at.File, a.Dir+"/")
			mark := st.ok.S(m.theme.sym("✔", "+"))
			switch {
			case at.Manual:
				where, mark = "by hand", st.muted.S(m.theme.sym("○", "o"))
			case at.File == "":
				where, mark = "in the old override", st.warn.S("!")
			case !at.Lines:
				mark = st.warn.S("!")
				where += " (gone)"
			}
			out = append(out, mark+" "+m.theme.Truncate(at.Service+" "+m.arrow()+" "+at.Network+" as "+at.Alias, max(1, w-2)))
			out = append(out, "  "+st.muted.S(m.theme.Truncate(where+"  # ngitool", max(1, w-2))))
		}
	}
	if len(a.Routes) > 0 {
		out = m.heading(out, "Routes")
		for _, r := range a.Routes {
			out = append(out, m.theme.Truncate(r, w))
		}
	}
	return out
}

func (m Model) poolDetail(p Pool, w int) []string {
	st := m.theme.st
	right, _ := m.poolHealth(p.Members)
	out := []string{right}
	out = append(out, "")
	out = m.grid(out, w, "Instance", p.Instance, false)
	out = m.grid(out, w, "Method", p.Method, false)
	out = m.grid(out, w, "Scheme", p.Scheme, false)
	if p.Previous > 0 {
		out = m.grid(out, w, "Switch", fmt.Sprintf("%d old members kept as backup", p.Previous)+st.muted.S(" (pool switch --confirm)"), true)
	}
	out = m.heading(out, "Members")
	for _, mb := range p.Members {
		out = append(out, m.memberLine(mb, w))
	}
	if len(p.Routes) > 0 {
		out = m.heading(out, "Routes")
		for _, r := range p.Routes {
			out = append(out, m.theme.Truncate(r, w))
		}
	}
	return out
}

func (m Model) certDetail(c Cert, w int) []string {
	st := m.theme.st
	out := []string{m.daysLeft(c)}
	if c.Err != "" {
		out = m.wrapLines(out, c.Err, w, "", st.muted)
	}
	out = append(out, "")
	out = m.grid(out, w, "Instance", c.Instance, false)
	kind := c.Kind
	if c.Challenge != "" {
		kind += " " + m.dot() + " " + c.Challenge + "-01"
	}
	out = m.grid(out, w, "Kind", kind, false)
	out = m.grid(out, w, "Issuer", c.Issuer, false)
	if c.Zone != "" {
		out = m.grid(out, w, "Zone", c.Zone+st.muted.S(" "+m.dot()+" "+c.Trust+" zone certificate"), false)
	}
	if !c.NotAfter.IsZero() {
		out = m.grid(out, w, "Expires", c.NotAfter.UTC().Format("2006-01-02"), false)
	}
	if c.AOP {
		out = m.grid(out, w, "AOP", "on — only Cloudflare may connect", false)
	}
	out = m.heading(out, "Names")
	for _, n := range c.Names {
		out = append(out, m.theme.Truncate(n, w))
	}
	out = m.heading(out, "Used by")
	if len(c.Routes) == 0 {
		out = append(out, st.muted.S("no route"))
	}
	for _, r := range c.Routes {
		out = append(out, m.theme.Truncate(r, w))
	}
	return out
}

func (m Model) domainDetail(dm Domain, w int) []string {
	st := m.theme.st
	head := m.domainSym(dm.Status) + " "
	switch {
	case dm.Err != "":
		head += st.muted.S("NS lookup failed")
	case dm.Status == DomainOK:
		head += st.ok.S("its name servers agree")
	case dm.Status == DomainWarn && dm.DNS == "":
		head += st.warn.S("DNS host not recorded")
	case dm.Status == DomainWarn:
		head += st.warn.S("its name servers name another DNS host")
	default:
		head += st.muted.S("not looked up yet")
	}
	if at := m.since(dm.At); at != "" {
		head += st.muted.S(" " + m.dot() + " " + at)
	}
	out := []string{head}
	if dm.Err != "" {
		out = m.wrapLines(out, dm.Err, w, "", st.muted)
	}
	out = append(out, "")
	rec := st.warn.S("not recorded — e sets it")
	if dm.DNS != "" {
		rec = dm.DNS
	}
	out = m.grid(out, w, "DNS", rec, false)
	if dm.Detected != "" {
		out = m.grid(out, w, "Detected", dm.Detected, false)
	}
	if len(dm.NS) > 0 {
		out = m.grid(out, w, "NS", strings.Join(dm.NS, ", "), true)
	}
	certs := st.muted.S("none")
	if len(dm.Certs) > 0 {
		certs = strings.Join(dm.Certs, ", ")
	}
	out = m.grid(out, w, "Zone certs", certs, true)
	if len(dm.Proxied) > 0 {
		out = m.grid(out, w, "Proxied", strings.Join(dm.Proxied, ", "), true)
	}
	if !dm.Recorded {
		out = append(out, "", m.theme.Truncate(st.muted.S("only its routes name it — a records it"), w))
	}
	out = m.heading(out, "Routes")
	if len(dm.Routes) == 0 {
		out = append(out, st.muted.S("none"))
	}
	for _, r := range dm.Routes {
		out = append(out, m.theme.Truncate(r, w))
	}
	out = append(out, "", m.theme.Truncate(st.muted.S("NgiTool never changes DNS: make the A records at this DNS host"), w))
	return out
}

func (m Model) instanceDetail(in Instance, w int) []string {
	st := m.theme.st
	out := []string{m.stateDot(in.State) + " " + in.State + st.muted.S(" "+m.dot()+" "+in.Kind)}
	out = append(out, "")
	out = m.grid(out, w, "Version", in.Version, false)
	front := st.muted.S("no")
	if in.FrontDoor {
		front = st.ok.S("yes — owns :443 (or :80)")
	}
	out = m.grid(out, w, "Front door", front, false)
	out = m.grid(out, w, "Config", in.Conf, true)
	switch {
	case in.Managed != "":
		out = m.grid(out, w, "Managed by", st.warn.S(in.Managed)+st.muted.S(" — read-only for NgiTool"), false)
	case in.Adopted:
		out = m.grid(out, w, "Adopted", in.Layout+" layout", false)
	default:
		out = m.grid(out, w, "Adopted", st.muted.S("no"), false)
	}
	if in.Write != "" {
		out = m.grid(out, w, "Write", st.muted.S(in.Write), true)
	}
	out = m.grid(out, w, "Routes", strconv.Itoa(in.Routes), false)
	if in.Edge != "" && m.data != nil {
		for _, e := range m.data.Edges {
			if e.Dir == in.Edge {
				out = append(out, m.edgeDetail(e, w)...)
			}
		}
	}
	return out
}

func (m Model) edgeDetail(e Edge, w int) []string {
	st := m.theme.st
	out := m.heading(nil, "Edge stack")
	out = m.grid(out, w, "Directory", e.Dir, true)
	out = m.grid(out, w, "Project", e.Project, false)
	for _, s := range e.Services {
		state := s.State
		if state == "" {
			state = "not created"
		}
		out = append(out, m.cols(m.stateDot(s.State), st.text.S(s.Name), state, "", w))
	}
	return out
}

func (m Model) checkDetail(i int, w int) []string {
	if i >= len(m.checks) {
		return nil
	}
	c := m.checks[i]
	st := m.theme.st
	out := []string{m.checkSym(c.Status) + " " + c.Status}
	if c.Group != "" {
		out = append(out, st.muted.S(c.Group))
	}
	out = append(out, "")
	if c.Detail != "" {
		out = m.wrapLines(out, c.Detail, w, "", st.text)
	}
	if c.Fix != "" {
		out = append(out, "")
		out = m.wrapLines(out, m.arrow()+" "+c.Fix, w, "", st.key)
	}
	return out
}

func (m Model) problemDetail(p Problem, w int) []string {
	out := m.glance(nil, w)
	out = m.problemsBlock(out, []Problem{p}, w)
	if p.Key != "" {
		out = append(out, "", m.theme.st.muted.S("enter goes to "+sectionTitles[sectionOf(p.Section)]))
	}
	return out
}
