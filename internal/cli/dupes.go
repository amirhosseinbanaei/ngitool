package cli

import (
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// targetContainers are the containers a member sends traffic to, by name:
// a container member's own, a compose service's (from the containers'
// project/service labels), or the one its resolved Host names.
func targetContainers(rep *discover.Report, m model.Member) map[string]bool {
	out := map[string]bool{}
	switch m.Kind {
	case model.KindContainer:
		out[m.Ref] = true
	case model.KindService:
		proj, svc, _ := strings.Cut(m.Ref, "/")
		if rep != nil {
			for _, c := range rep.Containers {
				if c.Project == proj && c.Service == svc {
					out[c.Name] = true
				}
			}
		}
	}
	if m.Host != "" && rep != nil && rep.Container(m.Host) != nil {
		out[m.Host] = true
	}
	return out
}

// sameTarget reports whether two members send traffic to the same place:
// the same port and either the same resolved host, or a container both
// reach (container:badum-site:3000 and service:badum-site/app:3000). Label
// comparison alone let both into one pool — the upstream then listed the
// same server twice and doubled its weight.
func sameTarget(rep *discover.Report, a, b model.Member) bool {
	if a.Port != b.Port || a.Kind == model.KindStatic || b.Kind == model.KindStatic || a.Kind == model.KindUnix || b.Kind == model.KindUnix {
		return a.Label() == b.Label()
	}
	if a.Label() == b.Label() || (a.Host != "" && a.Host == b.Host) {
		return true
	}
	ca, cb := targetContainers(rep, a), targetContainers(rep, b)
	for n := range ca {
		if cb[n] {
			return true
		}
	}
	return false
}

// duplicateOf returns the label of the member of p that m duplicates, or "".
func duplicateOf(rep *discover.Report, p model.Pool, m model.Member) string {
	for _, x := range p.Members {
		if sameTarget(rep, x, m) {
			return x.Label()
		}
	}
	return ""
}

// poolDuplicates lists every pair of members of p that reach the same
// target, as "a = b" (doctor).
func poolDuplicates(rep *discover.Report, p model.Pool) []string {
	var out []string
	for i := range p.Members {
		for j := i + 1; j < len(p.Members); j++ {
			if sameTarget(rep, p.Members[i], p.Members[j]) {
				out = append(out, p.Members[i].Label()+" = "+p.Members[j].Label())
			}
		}
	}
	return out
}
