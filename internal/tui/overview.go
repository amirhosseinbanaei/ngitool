package tui

import (
	"fmt"
	"sort"
	"strings"
)

// counts are the header's and the Overview's numbers.
type counts struct {
	routes, up, down, stale, none, off int
	apps, running, stopped, detached   int
	linesGone                          int
	certs, expiring, expired           int
	domains, dnsWarn                   int
}

func (m Model) counts() counts {
	var c counts
	d := m.data
	if d == nil {
		return c
	}
	now := m.opts.Now()
	c.routes = len(d.Routes)
	for _, r := range d.Routes {
		switch {
		case !r.Enabled:
			c.off++
		case r.Health.State == HealthUp:
			c.up++
		case r.Health.State == HealthDown:
			c.down++
		case r.Health.State == HealthStale:
			c.stale++
		default:
			c.none++
		}
	}
	c.apps = len(d.Apps)
	for _, a := range d.Apps {
		switch {
		case a.Status == "detached" || a.Status == "missing":
			c.detached++
		case a.Status == "lines missing":
			c.linesGone++
		case a.Up > 0:
			c.running++
		default:
			c.stopped++
		}
	}
	c.certs = len(d.Certs)
	for _, ct := range d.Certs {
		switch {
		case ct.Err != "" || (!ct.NotAfter.IsZero() && ct.NotAfter.Before(now)):
			c.expired++
		case !ct.NotAfter.IsZero() && ct.NotAfter.Sub(now).Hours() < 21*24:
			c.expiring++
		}
	}
	c.domains = len(d.Domains)
	for _, dm := range d.Domains {
		if dm.Status == DomainWarn {
			c.dnsWarn++
		}
	}
	return c
}

// problems are everything that needs attention, errors first.
func (m Model) problems() []Problem {
	d := m.data
	if d == nil {
		return nil
	}
	var out []Problem
	now := m.opts.Now()
	stale := 0
	for _, r := range d.Routes {
		if !r.Enabled {
			continue
		}
		if r.Health.State == HealthDown {
			text := r.ID + " is down"
			if r.Health.Status > 0 {
				text += fmt.Sprintf(" (%d)", r.Health.Status)
			} else if r.Health.Detail != "" {
				text += ": " + r.Health.Detail
			}
			out = append(out, Problem{Level: LevelError, Text: text, Fix: "ngitool route check " + r.ID, Section: "routes", Key: r.ID})
		}
		if r.Health.State == HealthStale {
			stale++
		}
		for _, p := range r.Problems {
			p.Section, p.Key = "routes", r.ID
			if !strings.HasPrefix(p.Text, r.ID) {
				p.Text = r.ID + ": " + p.Text
			}
			out = append(out, p)
		}
	}
	if stale > 0 {
		out = append(out, Problem{Level: LevelNote, Text: plural(stale, "route") + " not checked in 24 h", Fix: "press c to check every route now", Section: "routes"})
	}
	for _, a := range d.Apps {
		switch a.Status {
		case "detached", "missing":
			out = append(out, Problem{Level: LevelError, Text: "app " + a.Name + " is " + a.Status, Code: "DOCK-07", Fix: "ngitool app fix " + a.Name, Section: "apps", Key: a.Name})
		case "lines missing":
			out = append(out, Problem{Level: LevelWarn, Text: "app " + a.Name + ": the network lines are gone from the compose file", Code: "DOCK-07", Fix: "ngitool app fix " + a.Name, Section: "apps", Key: a.Name})
		}
		if a.Override != "" {
			out = append(out, Problem{Level: LevelNote, Text: "app " + a.Name + " still runs with an override file", Fix: "ngitool app inline " + a.Name, Section: "apps", Key: a.Name})
		}
	}
	for _, c := range d.Certs {
		key := c.Instance + "|" + c.Name
		switch {
		case c.Err != "":
			out = append(out, Problem{Level: LevelError, Text: "certificate " + c.Name + ": " + c.Err, Section: "certs", Key: key})
		case c.NotAfter.IsZero():
		case c.NotAfter.Before(now):
			out = append(out, Problem{Level: LevelError, Text: "certificate " + c.Name + " has expired", Code: "CERT-02", Fix: "ngitool cert renew " + c.Name, Section: "certs", Key: key})
		case c.NotAfter.Sub(now).Hours() < 21*24:
			days := int(c.NotAfter.Sub(now).Hours() / 24)
			out = append(out, Problem{Level: LevelWarn, Text: fmt.Sprintf("certificate %s expires in %d days", c.Name, days), Code: "CERT-02", Fix: "ngitool cert renew " + c.Name, Section: "certs", Key: key})
		}
	}
	for _, dm := range d.Domains {
		if dm.Status != DomainWarn {
			continue
		}
		text := "domain " + dm.Name + ": its name servers say " + dm.Detected + ", recorded " + dm.DNS
		if dm.DNS == "" {
			text = "domain " + dm.Name + ": DNS host not recorded (NS say " + dm.Detected + ")"
		}
		out = append(out, Problem{Level: LevelWarn, Text: text, Fix: "ngitool domain edit " + dm.Name + " --dns-host <host>", Section: "dns", Key: dm.Name})
	}
	for _, c := range m.checks {
		if c.Status == "fail" {
			out = append(out, Problem{Level: LevelError, Text: "doctor: " + c.Label + " — " + c.Detail, Fix: c.Fix, Section: "doctor", Key: c.Group + "|" + c.Label})
		}
	}
	for _, n := range d.Notes {
		out = append(out, Problem{Level: LevelNote, Text: n})
	}
	rank := map[string]int{LevelError: 0, LevelWarn: 1, LevelNote: 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] < rank[out[j].Level] })
	return out
}

// sectionErrors reports a section with an error problem (its tab number
// turns Err).
func (m Model) sectionErrors() [sectionCount]bool {
	var out [sectionCount]bool
	for _, p := range m.problems() {
		if p.Level == LevelError && p.Section != "" {
			out[sectionOf(p.Section)] = true
		}
	}
	return out
}

// glance is the Overview's summary: counts, front door, last apply.
func (m Model) glance(out []string, w int) []string {
	st := m.theme.st
	d := m.data
	if d == nil {
		return out
	}
	c := m.counts()
	sep := st.muted.S("  ")
	part := func(n int, sym, word string, p paint) string {
		if n == 0 {
			return ""
		}
		return p.S(fmt.Sprintf("%s %d %s", sym, n, word))
	}
	join := func(ps ...string) string {
		var keep []string
		for _, p := range ps {
			if p != "" {
				keep = append(keep, p)
			}
		}
		if len(keep) == 0 {
			return st.muted.S("—")
		}
		return strings.Join(keep, sep)
	}
	t := m.theme
	out = append(out, st.accentBold.S("At a glance"))
	out = m.grid(out, w, "Routes", st.text.S(fmt.Sprint(c.routes))+"  "+join(
		part(c.up, t.sym("●", "*"), "up", st.ok), part(c.down, t.sym("✖", "x"), "down", st.err),
		part(c.stale, t.sym("◍", "~"), "stale", st.warn), part(c.none, t.sym("○", "o"), "not checked", st.muted),
		part(c.off, t.sym("–", "-"), "disabled", st.muted)), false)
	out = m.grid(out, w, "Apps", st.text.S(fmt.Sprint(c.apps))+"  "+join(
		part(c.running, t.sym("●", "*"), "running", st.ok), part(c.stopped, t.sym("○", "o"), "stopped", st.warn),
		part(c.linesGone, "!", "lines missing", st.warn), part(c.detached, t.sym("✖", "x"), "detached", st.err)), false)
	out = m.grid(out, w, "Pools", st.text.S(fmt.Sprint(len(d.Pools))), false)
	out = m.grid(out, w, "Certs", st.text.S(fmt.Sprint(c.certs))+"  "+join(
		part(c.expiring, "!", "expiring", st.warn), part(c.expired, t.sym("✖", "x"), "expired", st.err)), false)
	onCF := 0
	for _, dm := range d.Domains {
		if dm.DNS == "Cloudflare" {
			onCF++
		}
	}
	out = m.grid(out, w, "Domains", st.text.S(fmt.Sprint(c.domains))+"  "+join(
		part(onCF, t.sym("☁", "c"), "on Cloudflare", st.text), part(c.dnsWarn, "!", "DNS to check", st.warn)), false)
	front := st.muted.S("none found")
	if d.FrontDoor != "" {
		front = d.FrontDoor
	}
	out = m.grid(out, w, "Front door", front, false)
	last := st.muted.S("never")
	if !d.LastApply.IsZero() {
		last = m.since(d.LastApply) + st.muted.S(" on "+d.LastApplyOn)
	}
	out = m.grid(out, w, "Last apply", last, false)
	edges := 0
	for _, in := range d.Instances {
		if in.Kind == "edge" {
			edges++
		}
	}
	out = m.grid(out, w, "Instances", fmt.Sprintf("%d nginx", len(d.Instances))+st.muted.S(fmt.Sprintf(" %s %d edge", m.dot(), max(edges, len(d.Edges)))), false)
	return out
}

func checkCounts(cs []Check) (ok, warn, fail int) {
	for _, c := range cs {
		switch c.Status {
		case "ok":
			ok++
		case "warn":
			warn++
		default:
			fail++
		}
	}
	return
}

// ── actions per section ──────────────────────────────────────────────────────

// action is what a key does in a section: the command, and how to ask.
type action struct {
	args    []string
	write   bool // needs root
	danger  bool // the confirm modal first (default No)
	title   string
	body    []string
	rebuild string // b: the rebuild modal for this app
}

// actionFor maps a, e, x, u, b, l, r to the selection's command, or why
// there is none here.
func (m Model) actionFor(k string) (action, string) {
	it := m.selected()
	d := m.data
	sel := func() string {
		if it == nil {
			return ""
		}
		return it.key
	}
	name := sectionShort[m.section]
	none := func() (action, string) {
		return action{}, "nothing for " + k + " in " + name + " — ? lists the keys"
	}
	pick := func() (action, string) { return action{}, "select a row first" }
	switch k {
	case "r":
		args := []string{"reload"}
		if inst := m.selectedInstance(); inst != "" {
			args = append(args, inst)
		}
		return action{args: args, write: true}, ""
	case "a":
		switch m.section {
		case secOverview, secRoutes:
			return action{args: []string{"route", "add"}, write: true}, ""
		case secApps:
			return action{args: []string{"app", "link"}, write: true}, ""
		case secPools:
			if it == nil {
				return pick()
			}
			return action{args: []string{"pool", "member", "add", sel()}, write: true}, ""
		case secCerts:
			return action{args: []string{"cert", "add"}, write: true}, ""
		case secDNS:
			return action{args: []string{"domain", "add"}, write: true}, ""
		case secEdge:
			return action{args: []string{"edge", "init"}, write: true}, ""
		}
		return none()
	}
	if it == nil {
		if m.section == secDoctor || m.section == secOverview {
			return none()
		}
		return pick()
	}
	switch m.section {
	case secRoutes:
		r := m.route(sel())
		if r == nil {
			return pick()
		}
		switch k {
		case "e":
			return action{args: []string{"route", "edit", r.ID}, write: true}, ""
		case "x":
			return action{args: []string{"route", "rm", r.ID}, write: true, danger: true, title: "Remove route",
				body: []string{"Remove " + r.ID + "?", "ngitool route rm shows what goes with it and asks again."}}, ""
		case "u":
			if !r.Enabled {
				return action{args: []string{"route", "enable", r.ID}, write: true}, ""
			}
			return action{}, r.ID + " is already enabled"
		case "l":
			if strings.HasPrefix(r.Instance, "edge:") {
				return action{args: []string{"edge", "logs", r.Host}}, ""
			}
			return action{}, "access logs are followed for edge stack routes only"
		}
	case secApps:
		a := m.app(sel())
		if a == nil {
			return pick()
		}
		switch k {
		case "u":
			return action{args: []string{"app", "up", a.Name}, write: true}, ""
		case "b":
			return action{write: true, rebuild: a.Name}, ""
		case "l":
			return action{args: []string{"app", "logs", a.Name}}, ""
		case "x":
			return action{args: []string{"app", "unlink", a.Name}, write: true, danger: true, title: "Unlink app",
				body: []string{"Unlink " + a.Name + "?", "Its routes go and NgiTool's network lines leave " + a.Project + "'s compose file."}}, ""
		case "e":
			return action{args: []string{"app", "attach", a.Name}, write: true}, ""
		}
	case secPools:
		switch k {
		case "x":
			return action{args: []string{"pool", "rm", sel()}, write: true, danger: true, title: "Remove pool",
				body: []string{"Remove pool " + sel() + "?", "The routes that use it go too."}}, ""
		case "e":
			return action{args: []string{"pool", "show", sel()}}, ""
		}
	case secCerts:
		_, cname, _ := strings.Cut(sel(), "|")
		switch k {
		case "x":
			return action{args: []string{"cert", "rm", cname}, write: true, danger: true, title: "Remove certificate",
				body: []string{"Remove certificate " + cname + "?", "ngitool cert rm moves or removes the routes using it, and asks again."}}, ""
		case "u":
			return action{args: []string{"cert", "renew", cname}, write: true}, ""
		}
	case secDNS:
		recorded := false
		for _, dm := range d.Domains {
			if dm.Name == sel() {
				recorded = dm.Recorded
			}
		}
		switch k {
		case "e":
			if !recorded {
				return action{args: []string{"domain", "add", sel()}, write: true}, ""
			}
			return action{args: []string{"domain", "edit", sel()}, write: true}, ""
		case "x":
			if !recorded {
				return none()
			}
			return action{args: []string{"domain", "rm", sel()}, write: true, danger: true, title: "Remove domain",
				body: []string{"Remove domain " + sel() + "?", "ngitool domain rm shows its hosts and certificate first, and asks again. DNS records are not touched."}}, ""
		}
	case secEdge:
		id, isInst := strings.CutPrefix(sel(), "i|")
		dir, _ := strings.CutPrefix(sel(), "e|")
		edge := ""
		if isInst {
			for _, in := range d.Instances {
				if in.ID == id {
					edge = in.Edge
				}
			}
		} else {
			edge = dir
		}
		switch k {
		case "u":
			if edge != "" {
				return action{args: []string{"edge", "up"}, write: true}, ""
			}
		case "l":
			if edge != "" {
				return action{args: []string{"edge", "logs"}}, ""
			}
		case "e":
			if isInst {
				return action{args: []string{"inspect", id}}, ""
			}
		case "x":
			if isInst {
				return action{args: []string{"instance", "release", id}, write: true, danger: true, title: "Release instance",
					body: []string{"Release " + id + "?", "Every NgiTool file and its routes leave this nginx."}}, ""
			}
		}
	}
	return none()
}

// selectedInstance is the instance the selection is on, for r (reload).
func (m Model) selectedInstance() string {
	it := m.selected()
	if it == nil || m.data == nil {
		return ""
	}
	switch m.section {
	case secRoutes:
		if r := m.route(it.key); r != nil {
			return r.Instance
		}
	case secPools:
		for _, p := range m.data.Pools {
			if p.Name == it.key {
				return p.Instance
			}
		}
	case secEdge:
		if id, ok := strings.CutPrefix(it.key, "i|"); ok {
			return id
		}
	}
	return ""
}

func (m Model) route(id string) *Route {
	if m.data == nil {
		return nil
	}
	for i := range m.data.Routes {
		if m.data.Routes[i].ID == id {
			return &m.data.Routes[i]
		}
	}
	return nil
}

func (m Model) app(name string) *App {
	if m.data == nil {
		return nil
	}
	for i := range m.data.Apps {
		if m.data.Apps[i].Name == name {
			return &m.data.Apps[i]
		}
	}
	return nil
}
