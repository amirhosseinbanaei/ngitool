package compose

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/execx"
)

// aliasFormat is one line per container: name, tab, its networks as JSON.
const aliasFormat = `{{.Name}}	{{json .NetworkSettings.Networks}}`

// WithAliases fills Aliases of the running containers with one `docker
// inspect`: the names each network resolves to it (Aliases and DNSNames).
// It is what tells a container started with other compose files, but on
// the right network with the right alias, from one that really dropped off
// it (DOCK-07). A failed inspect leaves Aliases nil: callers then judge by
// the files alone, as before.
func WithAliases(ctx context.Context, r execx.Runner, cs []Ctr) {
	var names []string
	for _, c := range cs {
		if c.Running {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	res := r.Run(ctx, "docker", append([]string{"inspect", "--format", aliasFormat}, names...), execx.Opts{Timeout: 20 * time.Second})
	if res.Code != 0 {
		return
	}
	got := ParseAliases(res.Stdout)
	for i := range cs {
		if a, ok := got[cs[i].Name]; ok {
			cs[i].Aliases = a
		}
	}
}

// ParseAliases reads aliasFormat lines into container → network → names.
func ParseAliases(out string) map[string]map[string][]string {
	all := map[string]map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		name, js, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		var nets map[string]struct {
			Aliases  []string `json:"Aliases"`
			DNSNames []string `json:"DNSNames"`
		}
		if json.Unmarshal([]byte(js), &nets) != nil {
			continue
		}
		m := map[string][]string{}
		for n, v := range nets {
			seen := map[string]bool{}
			for _, a := range append(append([]string{}, v.Aliases...), v.DNSNames...) {
				if a != "" && !seen[a] {
					seen[a] = true
					m[n] = append(m[n], a)
				}
			}
			if m[n] == nil {
				m[n] = []string{}
			}
		}
		all[strings.TrimPrefix(name, "/")] = m
	}
	return all
}
