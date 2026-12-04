package apply

import (
	"fmt"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/render"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// Drift choices (APPLY-05).
const (
	DriftOverwrite = "overwrite"
	DriftAdopt     = "adopt"
	DriftAbort     = "abort"
)

// drift shows each hand edit (what NgiTool wrote → what is on disk) and
// asks: overwrite, adopt the added lines into state as extra directives,
// or abort. It returns the file set to write.
func (t *tx) drift(files []string, disk Disk, want *built) (*built, error) {
	wrote, err := t.build(t.c.Before)
	if err != nil {
		return nil, err
	}
	ui.Heading("Edited by hand", "managed files whose body no longer matches their hash (APPLY-05)")
	canAdopt := true
	why := ""
	for _, p := range files {
		ui.Plain(indentDiff(ui.Diff(ui.UnifiedDiff(p+" (as NgiTool wrote it)", p+" (on disk)", wrote.files[p], disk[p]))))
		if t.owner(render.Parse(disk[p]).ID) == nil {
			canAdopt = false
			why = "the entry file and the shared snippet cannot be adopted"
		} else if err := adoptable(render.Parse(wrote.files[p]).Body, render.Parse(disk[p]).Body); err != nil {
			canAdopt = false
			why = p + ": " + err.Error()
		}
	}
	if t.o.DryRun {
		ui.Hint("--dry-run: the diff below assumes overwrite")
		return want, nil
	}
	choice := t.o.OnDrift
	if choice == "" {
		if t.d.Ask == nil {
			choice = DriftAbort
		} else if choice, err = t.d.Ask.Drift(files, canAdopt); err != nil {
			return nil, err
		}
	}
	switch choice {
	case DriftOverwrite:
		return want, nil
	case DriftAdopt:
		if !canAdopt {
			ui.Fail(why + " — overwrite or abort")
			ui.Hint("to keep a hand edit like this, put it in a file of your own without the NgiTool marker (e.g. locations/<host>/custom.conf): NgiTool never rewrites those")
			return nil, ErrAborted
		}
		for _, p := range files {
			added, removed := lineDiff(render.Parse(wrote.files[p]).Body, render.Parse(disk[p]).Body)
			x := t.owner(render.Parse(disk[p]).ID)
			x.add(added)
			if len(removed) > 0 {
				ui.Warning(p + ": removed lines cannot be adopted and come back: " + strings.Join(trimAll(removed), " · "))
			}
		}
		return t.build(t.c.Next)
	}
	return nil, ErrAborted
}

// extra is where adopted directives go.
type extra struct {
	add func(lines []scoped)
}

type scoped struct {
	text  string
	depth int // 1: server/upstream level, 2+: inside a location
}

// owner finds the route or pool a managed file belongs to.
func (t *tx) owner(id string) *extra {
	kind, name, _ := strings.Cut(id, ":")
	switch kind {
	case "route":
		r := t.c.Next.Route(name)
		if r == nil {
			return nil
		}
		path := r.Path != ""
		return &extra{add: func(ls []scoped) {
			for _, l := range ls {
				if !path && l.depth <= 1 {
					r.Extra = append(r.Extra, "server:"+l.text)
				} else {
					r.Extra = append(r.Extra, l.text)
				}
			}
		}}
	case "pool":
		p := t.c.Next.Pool(name)
		if p == nil {
			return nil
		}
		return &extra{add: func(ls []scoped) {
			for _, l := range ls {
				p.Extra = append(p.Extra, l.text)
			}
		}}
	}
	return nil
}

// lineDiff is the directive lines added to b and removed from a, with the
// block depth each added line sits at. Comments and blank lines are left
// out: they are not directives.
func lineDiff(a, b string) ([]scoped, []string) {
	count := map[string]int{}
	for _, l := range strings.Split(a, "\n") {
		count[strings.TrimSpace(l)]++
	}
	var added []scoped
	depth := 0
	for _, l := range strings.Split(b, "\n") {
		s := strings.TrimSpace(l)
		at := depth
		depth += strings.Count(s, "{") - strings.Count(s, "}")
		if count[s] > 0 {
			count[s]--
			continue
		}
		if s == "" || strings.HasPrefix(s, "#") || strings.ContainsAny(s, "{}") {
			continue
		}
		added = append(added, scoped{text: s, depth: at})
	}
	var removed []string
	for l, n := range count {
		if n > 0 && l != "" && !strings.HasPrefix(l, "#") {
			removed = append(removed, l)
		}
	}
	return added, removed
}

// repeatable directives may appear more than once in one block, so an
// added one next to a rendered one is a real addition, not a change.
var repeatable = map[string]bool{
	"add_header": true, "proxy_set_header": true, "grpc_set_header": true, "proxy_hide_header": true,
	"proxy_pass_header": true, "include": true, "allow": true, "deny": true, "set": true, "server": true,
	"error_page": true, "sub_filter": true, "more_set_headers": true, "more_clear_headers": true,
	"listen": true, "server_name": true, "rewrite": true,
}

// adoptable says why a hand edit cannot be kept as extra directives, or
// nil when it can (APPLY-05). Extras are flat lines placed in the route's
// location or server (or the pool's upstream), so a hand-added block
// (location /health { … }) would lose its scope and change every request,
// and a changed directive (proxy_read_timeout 120s → 600s) would be added
// next to the rendered one and make nginx -t refuse a duplicate.
func adoptable(wrote, disk string) error {
	added, removed := lineDiff(wrote, disk)
	for _, l := range strings.Split(disk, "\n") {
		s := strings.TrimSpace(l)
		if s == "" || strings.HasPrefix(s, "#") || !strings.ContainsAny(s, "{}") {
			continue
		}
		if !containsLine(wrote, s) {
			return fmt.Errorf("the edit adds or changes a block (%s) — blocks cannot be kept as extra directives", s)
		}
	}
	names := map[int]map[string]bool{}
	depth := 0
	for _, l := range strings.Split(wrote, "\n") {
		s := strings.TrimSpace(l)
		at := depth
		depth += strings.Count(s, "{") - strings.Count(s, "}")
		if s == "" || strings.HasPrefix(s, "#") || strings.ContainsAny(s, "{}") {
			continue
		}
		if names[at] == nil {
			names[at] = map[string]bool{}
		}
		names[at][directive(s)] = true
	}
	gone := map[string]bool{}
	for _, r := range removed {
		gone[directive(r)] = true
	}
	for _, a := range added {
		d := directive(a.text)
		if repeatable[d] {
			continue
		}
		if gone[d] || names[a.depth][d] {
			return fmt.Errorf("the edit changes %s, which NgiTool renders itself — set it with a route or pool option instead", d)
		}
	}
	return nil
}

func directive(line string) string {
	f := strings.Fields(strings.TrimSuffix(strings.TrimSpace(line), ";"))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func containsLine(body, line string) bool {
	for _, l := range strings.Split(body, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}

func trimAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strings.TrimSpace(x)
	}
	return out
}
