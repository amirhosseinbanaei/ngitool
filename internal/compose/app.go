package compose

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// App is a linked compose project (state.json "apps"). It replaces the
// legacy apps/ symlink folder: the files are referenced where they live,
// in merge order. Since prompt 7 an attached service's network lines live
// in the project's own compose file (edit.go), so a plain docker compose
// up keeps it on its nginx network.
type App struct {
	Name       string   `json:"name"`
	Project    string   `json:"projectName"`
	WorkingDir string   `json:"workingDir"`
	Files      []string `json:"files"`
	Profiles   []string `json:"profiles,omitempty"`
	EnvFiles   []string `json:"envFiles,omitempty"` // only when explicitly chosen
	// LegacyOverride is an override file the app still runs with: prompt
	// 4's /var/lib/ngitool/overrides/<app>.yaml, or a migrated legacy
	// apps/<app>/edge.override.yaml. It is passed as the last -f until
	// `ngitool app inline` moves its lines into the project's file.
	LegacyOverride string            `json:"legacyOverride,omitempty"`
	Attached       map[string]Attach `json:"attachedServices,omitempty"`
	// Mounts are externalized nginx configs (CONF-06), by service.
	Mounts   map[string][]Mount `json:"mounts,omitempty"`
	Owner    string             `json:"owner,omitempty"`
	LinkedAt string             `json:"linkedAt"`
	Last     *LastAction        `json:"lastAction,omitempty"`
}

// Attach is a service joined to an nginx instance's network.
type Attach struct {
	Network string   `json:"network"`
	Alias   string   `json:"alias"` // <app>-<service>: what routes use, never an IP (DOCK-16)
	Keys    []string `json:"keys"`  // the service's own network keys, kept so it stays on them
	// Manual: the user pasted the snippet into their own file; NgiTool
	// wrote nothing and checks only the network.
	Manual bool `json:"manual,omitempty"`
	// File is the compose file holding NgiTool's marked lines for the
	// service, Key the network key used in it.
	File string `json:"file,omitempty"`
	Key  string `json:"key,omitempty"`
}

// Mount is a host directory bind-mounted over a path in the container.
type Mount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	File     string `json:"file,omitempty"` // the compose file holding the marked lines
}

// LastAction is the last lifecycle command NgiTool ran on the app.
type LastAction struct {
	Action   string   `json:"action"`
	At       string   `json:"at"`
	OK       bool     `json:"ok"`
	Services []string `json:"services,omitempty"`
}

// Compose is the app as every compose run sees it: the project's own
// files, plus a legacy override until `ngitool app inline` (DOCK-07).
func (a App) Compose() Project {
	return Project{Name: a.Project, Dir: a.WorkingDir, Files: a.Expected(), Profiles: a.Profiles, EnvFiles: a.EnvFiles}
}

// Expected is the -f list a container of the app is started with.
func (a App) Expected() []string {
	out := append([]string{}, a.Files...)
	if a.LegacyOverride != "" && !contains(out, a.LegacyOverride) {
		out = append(out, a.LegacyOverride)
	}
	return out
}

// OwnFiles are the app's files without any override file.
func (a App) OwnFiles(overrides string) []string {
	var out []string
	for _, f := range a.Files {
		if !IsOverrideFile(f, overrides) {
			out = append(out, f)
		}
	}
	return out
}

// Overrides are the override files the app still runs with: the legacy
// one, and any in Files (a migrated edge.override.yaml as a second -f).
func (a App) Overrides(overrides string) []string {
	var out []string
	for _, f := range a.Expected() {
		if f == a.LegacyOverride || IsOverrideFile(f, overrides) {
			out = append(out, f)
		}
	}
	return out
}

// IsOverrideFile reports whether path is an override NgiTool (or the
// legacy edge CLI) wrote: a file in NgiTool's overrides directory, or an
// edge.override.yaml.
func IsOverrideFile(path, overrides string) bool {
	if filepath.Base(path) == "edge.override.yaml" {
		return true
	}
	return overrides != "" && filepath.Clean(filepath.Dir(path)) == filepath.Clean(overrides)
}

// Alias is the name a service of app gets on an nginx network (DOCK-16).
func Alias(app, service string) string { return app + "-" + service }

var appNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// ValidName checks an app name: lower case, digits, . _ -.
func ValidName(s string) error {
	if !appNameRE.MatchString(s) {
		return errors.New("lower-case letters, digits, . _ - (starting with a letter or digit)")
	}
	return nil
}

// UniqueName is base, or base-2, base-3 … when taken (cli/src/flows.mjs:829-833).
func UniqueName(base string, taken func(string) bool) string {
	base = ProjectName(base)
	if base == "" {
		base = "app"
	}
	name := base
	for i := 2; taken(name); i++ {
		name = base + "-" + strconv.Itoa(i)
	}
	return name
}

// ---- override -------------------------------------------------------------

// Meta is the JSON in a prompt 4 override's "# ngitool:" comment line;
// `ngitool app inline` reads it back when the YAML says less.
type Meta struct {
	App      string             `json:"app"`
	Services map[string]Attach  `json:"services,omitempty"`
	Mounts   map[string][]Mount `json:"mounts,omitempty"`
}

const metaPrefix = "# ngitool: "

// NetKey is the key NgiTool gives a network in a compose file.
func NetKey(network string) string {
	var b strings.Builder
	for _, r := range network {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return "ngt_" + b.String()
}

// q quotes a scalar for YAML (a JSON string is a valid YAML scalar).
func q(s string) string { b, _ := json.Marshal(s); return string(b) }

// ParseMeta reads the "# ngitool:" line back.
func ParseMeta(text string) (Meta, error) {
	for _, l := range strings.Split(text, "\n") {
		if j, ok := strings.CutPrefix(strings.TrimRight(l, "\r"), metaPrefix); ok {
			var m Meta
			if err := json.Unmarshal([]byte(j), &m); err != nil {
				return m, fmt.Errorf("the ngitool: line is not valid JSON: %v", err)
			}
			return m, nil
		}
	}
	return Meta{}, errors.New("no ngitool: line — not an override NgiTool wrote")
}

// ManualSnippet ports cli/src/apps.mjs manualSnippet: the lines to paste
// into the project's own compose file when NgiTool does not edit it.
func ManualSnippet(service string, at Attach) string {
	lines := []string{"services:", "  " + service + ":", "    networks:"}
	for _, k := range at.Keys {
		lines = append(lines, "      "+k+":")
	}
	key := NetKey(at.Network)
	lines = append(lines, "      "+key+":", "        aliases: ["+at.Alias+"]", "networks:", "  "+key+":", "    name: "+at.Network, "    external: true")
	return strings.Join(lines, "\n")
}

// OverridePath is where prompt 4 kept app's override.
func OverridePath(dir, app string) string { return filepath.Join(dir, app+".yaml") }

// Missing are the app's files that no longer exist (DOCK-10).
func (a App) Missing() []string {
	var out []string
	for _, f := range a.Files {
		if _, err := os.Stat(f); err != nil {
			out = append(out, f)
		}
	}
	if _, err := os.Stat(a.WorkingDir); err != nil {
		out = append(out, a.WorkingDir)
	}
	return out
}
