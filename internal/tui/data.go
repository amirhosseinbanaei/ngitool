// Package tui is NgiTool's dashboard: a full-screen Bubble Tea v2 program
// that shows routes, apps, pools, certificates, domains, instances and
// doctor's checks, and acts by launching the ngitool binary itself
// (tea.ExecProcess), so every wizard, confirm, diff and apply transaction is
// the CLI's own. It never writes state, nginx files or compose files, and it
// never takes the state lock.
//
// The data comes through a Source (internal/cli implements it); tests use a
// fake, so they never read real state or run docker.
package tui

import (
	"context"
	"time"
)

// Source is where the dashboard's data comes from. Every method may be slow;
// the model calls them in tea.Cmds, never in Update.
type Source interface {
	// Load reads state.json (without the lock), the health cache and the
	// certificate files, refreshes what want asks for first, and returns
	// everything composed with the last known docker, scan and DNS results.
	Load(ctx context.Context, want Refresh) (*Data, error)
	// CheckRoutes probes every enabled route through its instance and
	// records the result in the health cache (`ngitool route check`).
	CheckRoutes(ctx context.Context) ([]RouteCheck, error)
	// Doctor runs every doctor check (`ngitool doctor`).
	Doctor(ctx context.Context) ([]Check, error)
}

// Refresh names the slower parts Load should refresh before it composes.
type Refresh struct {
	Docker bool // docker ps + inspect: container states, networks, aliases
	Scan   bool // the nginx scan (the 60 s cache when it is fresh)
	DNS    bool // look up every domain's NS records (which DNS it is on)
	Fresh  bool // with Scan: scan now, not from the 60 s cache (R)
}

// Health states of a route or member.
const (
	HealthUp      = "up"      // reached its upstream
	HealthDown    = "down"    // 502/503/504 or no answer
	HealthStale   = "stale"   // the last probe is older than 24 h
	HealthNone    = "none"    // not probed yet
	HealthSkipped = "skipped" // could not be probed (no published port)
	HealthOff     = "off"     // the route is disabled
)

// Health is the last probe of a route or member.
type Health struct {
	State  string        `json:"state"`
	Status int           `json:"status,omitempty"`
	Took   time.Duration `json:"took,omitempty"`
	At     time.Time     `json:"at,omitzero"`
	Detail string        `json:"detail,omitempty"` // an error, a skip reason or a hint
}

// Problem is something that needs attention, with its edge-case ID and fix.
type Problem struct {
	Level   string `json:"level"` // error, warn, note
	Text    string `json:"text"`
	Code    string `json:"code,omitempty"`
	Fix     string `json:"fix,omitempty"`
	Section string `json:"section,omitempty"` // where Enter on it goes (Overview)
	Key     string `json:"key,omitempty"`     // the row it is about in that section
}

// Problem levels.
const (
	LevelError = "error"
	LevelWarn  = "warn"
	LevelNote  = "note"
)

// Member is one server of a pool.
type Member struct {
	Label  string `json:"label"`
	Kind   string `json:"kind"`
	Weight int    `json:"weight,omitempty"`
	Backup bool   `json:"backup,omitempty"`
	Down   bool   `json:"down,omitempty"`
	App    string `json:"app,omitempty"`
	Health Health `json:"health"`
}

// Route is a host or host/path NgiTool serves.
type Route struct {
	ID       string `json:"id"`
	Host     string `json:"host"`
	Path     string `json:"path,omitempty"`
	Instance string `json:"instance"`
	Pool     string `json:"pool"`
	Target   string `json:"target"` // the pool in one phrase: "app/web:3000", "3 members"
	Method   string `json:"method,omitempty"`
	Enabled  bool   `json:"enabled"`
	WWW      bool   `json:"www,omitempty"`
	// WWWRedirect: www.<host> only redirects to the host.
	WWWRedirect bool      `json:"wwwRedirect,omitempty"`
	HTTP        string    `json:"http,omitempty"` // redirect or serve on :80
	Cert        string    `json:"cert,omitempty"` // "" is plain HTTP
	DNS         string    `json:"dns,omitempty"`  // proxied, dns-only, skip
	App         string    `json:"app,omitempty"`
	Config      string    `json:"config,omitempty"` // the rendered file on this machine
	Health      Health    `json:"health"`
	Members     []Member  `json:"members,omitempty"`
	Problems    []Problem `json:"problems,omitempty"`
}

// Service is one compose service (or container) of an app or the edge stack.
type Service struct {
	Name    string `json:"name"`
	State   string `json:"state"` // running, exited, created, "" never started
	Health  string `json:"health,omitempty"`
	OnProxy bool   `json:"onProxy,omitempty"` // on its nginx network with its alias
}

// Attached is a service NgiTool keeps on nginx's network.
type Attached struct {
	Service string `json:"service"`
	Network string `json:"network"`
	Alias   string `json:"alias"`
	File    string `json:"file,omitempty"` // the compose file with the marked lines
	Key     string `json:"key,omitempty"`
	Manual  bool   `json:"manual,omitempty"`
	Lines   bool   `json:"lines"` // the marked lines are in File
}

// App is a linked compose project.
type App struct {
	Name     string     `json:"name"`
	Project  string     `json:"project"`
	Dir      string     `json:"dir"`
	Files    []string   `json:"files"`
	Override string     `json:"override,omitempty"` // a legacy override still passed (app inline)
	Status   string     `json:"status"`             // compose.Net*: ok, detached, lines missing, …
	Why      string     `json:"why,omitempty"`
	Note     string     `json:"note,omitempty"`
	Up       int        `json:"up"`
	Total    int        `json:"total"`
	Services []Service  `json:"services,omitempty"`
	Attached []Attached `json:"attached,omitempty"`
	Routes   []string   `json:"routes,omitempty"`
	Last     string     `json:"last,omitempty"` // the last lifecycle action
	LastAt   time.Time  `json:"lastAt,omitzero"`
}

// Pool is a load-balanced group of members.
type Pool struct {
	Name     string   `json:"name"`
	Instance string   `json:"instance"`
	Method   string   `json:"method"`
	Scheme   string   `json:"scheme"`
	Static   bool     `json:"static,omitempty"`
	Members  []Member `json:"members"`
	Routes   []string `json:"routes,omitempty"`
	Previous int      `json:"previous,omitempty"` // members kept by a blue/green switch
}

// Cert is a certificate NgiTool issued or imported.
type Cert struct {
	Name      string    `json:"name"`
	Instance  string    `json:"instance"`
	Kind      string    `json:"kind"`   // letsencrypt, origin-ca, custom, self-signed
	Issuer    string    `json:"issuer"` // from the file, else the kind
	Challenge string    `json:"challenge,omitempty"`
	Names     []string  `json:"names"`
	Zone      string    `json:"zone,omitempty"`  // a zone certificate of this domain
	Trust     string    `json:"trust,omitempty"` // origin or public, for zone certificates
	NotAfter  time.Time `json:"notAfter,omitzero"`
	Err       string    `json:"error,omitempty"` // the file is missing or unreadable
	AOP       bool      `json:"aop,omitempty"`
	Routes    []string  `json:"routes,omitempty"`
}

// Domain statuses: whether its NS records agree with the DNS host recorded.
const (
	DomainOK      = "ok"
	DomainWarn    = "warn"    // NS records name another host, or none is recorded
	DomainUnknown = "unknown" // not looked up yet, or the lookup failed
)

// Domain is a domain with the DNS it is on. NgiTool keeps no DNS
// credentials: the host is recorded (route add, domain add) and checked
// against the domain's public NS records.
type Domain struct {
	Name     string    `json:"name"`
	DNS      string    `json:"dns,omitempty"` // recorded: a DNS host label
	Detected string    `json:"detected,omitempty"`
	NS       []string  `json:"ns,omitempty"`
	Err      string    `json:"error,omitempty"` // the NS lookup failed
	Recorded bool      `json:"recorded"`        // false: only its routes name it
	Status   string    `json:"status"`
	At       time.Time `json:"at,omitzero"`
	Certs    []string  `json:"certs,omitempty"`   // its zone certificates
	Routes   []string  `json:"routes,omitempty"`  // routes of its hosts
	Proxied  []string  `json:"proxied,omitempty"` // hosts declared proxied by Cloudflare
}

// Instance is one nginx this server runs.
type Instance struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`  // host, container, compose, edge
	State     string `json:"state"` // running, stopped, defined
	Version   string `json:"version,omitempty"`
	FrontDoor bool   `json:"frontDoor,omitempty"`
	Managed   string `json:"managed,omitempty"` // another manager (swag, …)
	Adopted   bool   `json:"adopted,omitempty"`
	Layout    string `json:"layout,omitempty"`
	Write     string `json:"write,omitempty"` // "" may write; else why not
	Conf      string `json:"conf,omitempty"`
	Routes    int    `json:"routes"`
	Edge      string `json:"edge,omitempty"` // the edge stack's directory
}

// Edge is an edge stack NgiTool runs.
type Edge struct {
	Dir      string    `json:"dir"`
	Project  string    `json:"project"`
	Instance string    `json:"instance"`
	Services []Service `json:"services,omitempty"`
}

// Check is one doctor line.
type Check struct {
	Group  string `json:"group,omitempty"`
	Label  string `json:"label"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// RouteCheck is one row of a live route check.
type RouteCheck struct {
	Route  string `json:"route"`
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	Skip   string `json:"skipped,omitempty"`
}

// Data is everything the dashboard shows, as of Taken.
type Data struct {
	Taken     time.Time  `json:"taken"`
	Routes    []Route    `json:"routes"`
	Apps      []App      `json:"apps"`
	Pools     []Pool     `json:"pools"`
	Certs     []Cert     `json:"certs"`
	Domains   []Domain   `json:"domains"`
	Instances []Instance `json:"instances"`
	Edges     []Edge     `json:"edges"`
	FrontDoor string     `json:"frontDoor,omitempty"` // an instance id
	// LastApply is the newest snapshot an apply took, and on which instance.
	LastApply   time.Time `json:"lastApply,omitzero"`
	LastApplyOn string    `json:"lastApplyOn,omitempty"`
	// When the slower parts were last refreshed (zero: never).
	DockerAt time.Time `json:"dockerAt,omitzero"`
	ScanAt   time.Time `json:"scanAt,omitzero"`
	DNSAt    time.Time `json:"dnsAt,omitzero"`
	// Notes are partial failures worth a line: docker unreachable, no scan.
	Notes []string `json:"notes,omitempty"`
}
