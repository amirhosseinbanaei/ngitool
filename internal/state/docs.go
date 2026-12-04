package state

import "github.com/amirhosseinbanaei/NgiTool/internal/paths"

// Current schema numbers. Bump one and add a Migrations entry for the old
// number whenever a document's shape changes (edge case SYS-07).
const (
	ConfigSchema = 1
	StateSchema  = 7
)

// Config is /etc/ngitool/config.json.
type Config struct {
	Schema      int      `json:"schema"`
	UpdateCheck bool     `json:"updateCheck"`         // background "new version" notice
	Channel     string   `json:"channel"`             // "stable" or "prerelease"
	ScanRoots   []string `json:"scanRoots"`           // where compose projects are looked for (globs allowed)
	FrontDoor   string   `json:"frontDoor,omitempty"` // default instance that owns :80/:443
	Pinned      string   `json:"pinned,omitempty"`    // set by `update --version`, cleared by a plain update
	Snapshots   int      `json:"snapshots,omitempty"` // snapshots kept per instance (default 20)
	// PruneAfterNoCache is what `app rebuild --no-cache` prunes afterwards:
	// "dangling" (build cache nothing uses), "all" (every project's), "off".
	PruneAfterNoCache string `json:"pruneAfterNoCache,omitempty"`
}

// DefaultConfig is what a missing config.json means.
func DefaultConfig() Config {
	return Config{
		Schema:      ConfigSchema,
		UpdateCheck: true,
		Channel:     "stable",
		ScanRoots:   []string{"/home/*", "/root", "/opt", "/srv"},

		PruneAfterNoCache: "dangling",
	}
}

// State is the schema stamp of /var/lib/ngitool/state.json. The document
// itself (adopted instances, routes, pools) is model.State; state cannot
// import model, which builds on discover.
type State struct {
	Schema int `json:"schema"`
}

// Schema 0 is a file written before "schema" existed; it only needs the stamp.
var (
	ConfigMigrations = map[int]Migration{0: func(map[string]any) error { return nil }}
	StateMigrations  = map[int]Migration{
		0: func(map[string]any) error { return nil },
		// 1 → 2 (prompt 3): instances, pools and routes appear, empty.
		1: func(doc map[string]any) error {
			for _, k := range []string{"instances", "pools", "routes"} {
				if _, ok := doc[k]; !ok {
					doc[k] = []any{}
				}
			}
			return nil
		},
		// 2 → 3 (prompt 4): linked compose apps appear, empty.
		2: func(doc map[string]any) error {
			if _, ok := doc["apps"]; !ok {
				doc["apps"] = []any{}
			}
			return nil
		},
		// 3 → 4 (prompt 5): certificates, domains and edge stacks appear, empty.
		3: func(doc map[string]any) error {
			for _, k := range []string{"certs", "domains", "edges"} {
				if _, ok := doc[k]; !ok {
					doc[k] = []any{}
				}
			}
			return nil
		},
		// 4 → 5 (prompt 6): named DNS accounts appear, empty. Domains gain
		// account and certs (zone certificates), both absent until set.
		// Secrets are never read here: a migration runs without the edge
		// directories, so edge stacks' cloudflare.ini files are offered as
		// accounts at first use instead (EDGE-06).
		4: func(doc map[string]any) error {
			if _, ok := doc["dnsAccounts"]; !ok {
				doc["dnsAccounts"] = []any{}
			}
			return nil
		},
		// 5 → 6 (prompt 7): attached services' network lines move into the
		// project's compose file. An app's override path is kept, as
		// legacyOverride, so its compose runs still pass it; only `ngitool
		// app inline` moves the lines and deletes the file, never this.
		5: func(doc map[string]any) error {
			apps, _ := doc["apps"].([]any)
			for _, x := range apps {
				a, ok := x.(map[string]any)
				if !ok {
					continue
				}
				if ov, ok := a["overridePath"].(string); ok && ov != "" {
					a["legacyOverride"] = ov
				}
				delete(a, "overridePath")
			}
			return nil
		},
		// 6 → 7: DNS accounts are gone — NgiTool keeps no DNS credentials
		// and never changes records. A domain keeps its zone certificates
		// and gets "dns", the host it is on: cloudflare when its account
		// was a Cloudflare one, else the account's kind (manual: other).
		// Token files are left where they are (an edge stack's
		// secrets/cloudflare.ini still serves certbot renewals).
		6: func(doc map[string]any) error {
			kinds := map[string]string{}
			accts, _ := doc["dnsAccounts"].([]any)
			for _, x := range accts {
				if a, ok := x.(map[string]any); ok {
					n, _ := a["name"].(string)
					k, _ := a["kind"].(string)
					kinds[n] = k
				}
			}
			delete(doc, "dnsAccounts")
			doms, _ := doc["domains"].([]any)
			for _, x := range doms {
				d, ok := x.(map[string]any)
				if !ok {
					continue
				}
				acct, _ := d["account"].(string)
				switch k := kinds[acct]; {
				case k == "manual":
					d["dns"] = "other"
				case k != "":
					d["dns"] = k
				case acct == "cloudflare" || d["zone"] != nil:
					d["dns"] = "cloudflare"
				}
				delete(d, "account")
				delete(d, "zone")
			}
			return nil
		},
	}
)

func ConfigStore(p paths.Paths) Store {
	return Store{Path: p.Config, Schema: ConfigSchema, Migrations: ConfigMigrations}
}

func StateStore(p paths.Paths) Store {
	return Store{Path: p.State, Schema: StateSchema, Migrations: StateMigrations}
}

// LoadConfig returns the config with defaults for anything missing.
func LoadConfig(p paths.Paths) (Config, error) {
	c := DefaultConfig()
	_, err := ConfigStore(p).Load(&c)
	return c, err
}
