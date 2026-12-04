package compose

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Override is what an override file NgiTool no longer writes did for each
// service: prompt 4's /var/lib/ngitool/overrides/<app>.yaml, or the legacy
// edge CLI's apps/<app>/edge.override.yaml. `ngitool app inline` writes
// the same as marked lines into the project's own compose file.
type Override struct {
	Services map[string]*OverrideService `json:"services"`
}

// OverrideService is one service of an override.
type OverrideService struct {
	Nets   []OverrideNet `json:"nets,omitempty"`   // external networks it joins with an alias
	Keys   []string      `json:"keys,omitempty"`   // the other network keys it lists
	Mounts []Mount       `json:"mounts,omitempty"` // externalized configs (CONF-06)
}

// OverrideNet is a service on an external network with an alias.
type OverrideNet struct {
	Key     string `json:"key"`
	Network string `json:"network"`
	Alias   string `json:"alias"`
}

var legacyMetaRE = regexp.MustCompile(`(?m)^# edge: (\{.*\})\r?$`)

// ReadOverride reads an override's YAML; when that names no service it
// falls back to the "# ngitool:" (prompt 4) or "# edge:" (legacy) line.
func ReadOverride(b []byte) (*Override, error) {
	var doc struct {
		Services map[string]struct {
			Networks yaml.Node   `yaml:"networks"`
			Volumes  []yaml.Node `yaml:"volumes"`
		} `yaml:"services"`
		Networks map[string]yaml.Node `yaml:"networks"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	o := &Override{Services: map[string]*OverrideService{}}
	real := func(key string) string {
		n, ok := doc.Networks[key]
		if !ok {
			return ""
		}
		k := &yaml.Node{Kind: yaml.ScalarNode, Value: key}
		return netName(k, &n)
	}
	for name, s := range doc.Services {
		svc := &OverrideService{}
		nets := &s.Networks
		switch nets.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(nets.Content); i += 2 {
				key := nets.Content[i].Value
				al := aliasesOf(nets.Content[i+1])
				if net := real(key); net != "" && len(al) > 0 {
					svc.Nets = append(svc.Nets, OverrideNet{Key: key, Network: net, Alias: al[0]})
				} else {
					svc.Keys = append(svc.Keys, key)
				}
			}
		case yaml.SequenceNode:
			for _, it := range nets.Content {
				svc.Keys = append(svc.Keys, it.Value)
			}
		}
		for i := range s.Volumes {
			if m, ok := bindMount(&s.Volumes[i]); ok {
				svc.Mounts = append(svc.Mounts, m)
			}
		}
		if len(svc.Nets) > 0 || len(svc.Mounts) > 0 {
			o.Services[name] = svc
		}
	}
	if len(o.Services) > 0 {
		return o, nil
	}
	if m, err := ParseMeta(string(b)); err == nil {
		for svc, at := range m.Services {
			o.Services[svc] = &OverrideService{Nets: []OverrideNet{{Key: NetKey(at.Network), Network: at.Network, Alias: at.Alias}}, Keys: at.Keys}
		}
		for svc, ms := range m.Mounts {
			if o.Services[svc] == nil {
				o.Services[svc] = &OverrideService{}
			}
			o.Services[svc].Mounts = ms
		}
		return o, nil
	}
	if mm := legacyMetaRE.FindSubmatch(b); mm != nil {
		var meta struct {
			Network  string `json:"network"`
			Services map[string]struct {
				Alias string   `json:"alias"`
				Keys  []string `json:"keys"`
			} `json:"services"`
		}
		if json.Unmarshal(mm[1], &meta) == nil && meta.Network != "" {
			for svc, at := range meta.Services {
				o.Services[svc] = &OverrideService{Nets: []OverrideNet{{Key: NetKey(meta.Network), Network: meta.Network, Alias: at.Alias}}, Keys: at.Keys}
			}
		}
	}
	return o, nil
}

// Names are the override's services, sorted.
func (o *Override) Names() []string {
	var out []string
	for s := range o.Services {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// bindMount reads a volumes item as a host bind mount.
func bindMount(n *yaml.Node) (Mount, bool) {
	switch n.Kind {
	case yaml.MappingNode:
		var v struct {
			Type     string `yaml:"type"`
			Source   string `yaml:"source"`
			Target   string `yaml:"target"`
			ReadOnly bool   `yaml:"read_only"`
		}
		if n.Decode(&v) != nil || v.Type != "bind" || v.Source == "" || v.Target == "" {
			return Mount{}, false
		}
		return Mount{Source: v.Source, Target: v.Target, ReadOnly: v.ReadOnly}, true
	case yaml.ScalarNode:
		parts := strings.Split(n.Value, ":")
		if len(parts) < 2 || !strings.HasPrefix(parts[0], "/") {
			return Mount{}, false
		}
		return Mount{Source: parts[0], Target: parts[1], ReadOnly: len(parts) > 2 && strings.Contains(parts[2], "ro")}, true
	}
	return Mount{}, false
}
