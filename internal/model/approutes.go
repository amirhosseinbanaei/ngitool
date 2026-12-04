package model

import (
	"sort"

	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
)

// CtrOwner is the compose project and service a container belongs to,
// from its labels.
type CtrOwner struct{ Project, Service string }

// RoutesToAppVia is RoutesToApp plus routes whose pool reaches one of the
// app's containers by name (container:<name>): a route made before the
// app was linked, or with a container member on purpose, still depends on
// the app. owners maps container names to their compose project/service
// (the caller reads the labels); nil gives RoutesToApp's answer.
func (s *State) RoutesToAppVia(a compose.App, service string, owners map[string]CtrOwner) []string {
	var ids []string
	for _, r := range s.Routes {
		p := s.Pool(r.Pool)
		if p == nil {
			continue
		}
		for _, m := range p.Members {
			if m.OfApp(a, service) || m.containerOfApp(a, service, owners) {
				ids = append(ids, r.ID)
				break
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// containerOfApp reports whether a container member names a container of
// app (and of service, when given).
func (m Member) containerOfApp(a compose.App, service string, owners map[string]CtrOwner) bool {
	if m.Kind != KindContainer || owners == nil {
		return false
	}
	o, ok := owners[m.Ref]
	if !ok || o.Project != a.Project {
		return false
	}
	return service == "" || o.Service == service
}
