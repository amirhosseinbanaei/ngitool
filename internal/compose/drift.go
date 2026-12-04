package compose

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Network statuses of a linked app (app ls, route ls, doctor).
const (
	NetOK       = "ok"            // every attached service runs on its network with its alias
	NetDetached = "detached"      // an attached service is off its network: routes answer 502
	NetLines    = "lines missing" // NgiTool's network lines are gone from the compose file (DOCK-07)
	NetNone     = "not attached"  // nothing attached (no route needed it)
	NetStopped  = "stopped"       // nothing running to check
	NetMissing  = "missing"       // its files are gone (DOCK-10)
)

// DetachedWhy is the one-line explanation of NetDetached.
const DetachedWhy = "a service is off its nginx network (or lacks its alias) — its routes return 502"

// LinesWhy is the one-line explanation of NetLines (DOCK-07).
const LinesWhy = "the network lines NgiTool added to the compose file are gone (removed, or a git checkout reverted them) — the next docker compose up drops the service off its nginx network"

// OtherFilesNote is Drift.Note when a service runs from other compose
// files than the app's but is on its network with its alias: routes work.
const OtherFilesNote = "started with other compose files than the app's, but on its network with its alias — routes work"

// Drift is how a linked app's containers and files compare with what its
// routes need.
type Drift struct {
	Status string `json:"status"`
	Why    string `json:"why,omitempty"`
	Note   string `json:"note,omitempty"`
	// Services are the attached services that are off their network.
	Services []string `json:"services,omitempty"`
	// Lines are the attached services whose marked lines are gone.
	Lines []string `json:"lines,omitempty"`
	Up    int      `json:"up"`
	Total int      `json:"total"`
}

// LinesGone are the attached services whose network lines are no longer
// in their compose file (DOCK-07). Manual attachments and services a
// legacy override still carries have no File and are not checked here.
func (a App) LinesGone() []string {
	var out []string
	for svc, at := range a.Attached {
		if at.Manual || at.File == "" {
			continue
		}
		b, err := os.ReadFile(at.File)
		if err != nil || !HasNetwork(b, svc, at.Network, at.Alias) {
			out = append(out, svc)
		}
	}
	sort.Strings(out)
	return out
}

// Check judges each attached service by what routes need: the container
// is on its network with its alias. Containers are matched by the project
// label, so a copy started under another project name is not this app's.
// Started with other files than the app's is only a note.
func Check(a App, ctrs []Ctr) Drift {
	var d Drift
	var mine []Ctr
	for _, c := range ctrs {
		if c.Project == a.Project {
			mine = append(mine, c)
			d.Total++
			if c.Running {
				d.Up++
			}
		}
	}
	if miss := a.Missing(); len(miss) > 0 {
		d.Status, d.Why = NetMissing, "files gone: "+strings.Join(miss, ", ")+" — re-link: ngitool app unlink "+a.Name+" && ngitool app link <new path> (DOCK-10)"
		return d
	}
	if len(a.Attached) == 0 {
		d.Status = NetNone
		return d
	}
	d.Lines = a.LinesGone()
	expected := a.Expected()
	off := map[string]bool{}
	for _, c := range mine {
		at, ok := a.Attached[c.Service]
		if !ok || !c.Running {
			continue
		}
		// Aliases unknown (inspect failed): judge by the network alone.
		aliasOK := c.Aliases == nil || at.Alias == "" || contains(c.Aliases[at.Network], at.Alias)
		if !contains(c.Networks, at.Network) || !aliasOK {
			off[c.Service] = true
		} else if len(c.ConfigFiles) > 0 && !sameFiles(c.ConfigFiles, expected) {
			d.Note = OtherFilesNote
		}
	}
	for s := range off {
		d.Services = append(d.Services, s)
	}
	sort.Strings(d.Services)
	switch {
	case len(off) > 0:
		d.Status, d.Why, d.Note = NetDetached, DetachedWhy, ""
	case len(d.Lines) > 0:
		d.Status, d.Why = NetLines, LinesWhy
	case d.Up == 0:
		d.Status = NetStopped
	default:
		d.Status = NetOK
	}
	return d
}

func sameFiles(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if filepath.Clean(a[i]) != filepath.Clean(b[i]) {
			return false
		}
	}
	return true
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
