// Package dns is NgiTool's DNS through named accounts of pluggable
// providers. A provider kind is one Go type behind Provider, registered
// in Kinds: cloudflare, digitalocean, hetzner and manual (no API: every
// record is printed for the user to create by hand).
//
// Drivers use only net/http and encoding/json — no provider SDKs. A
// token is sent only to its provider's API and never printed, logged or
// stored outside the account's secret file (Secret).
//
// Adding a kind: one new file with a type implementing Provider and an
// init() that calls Register; docs/dns-providers.md walks through it.
package dns

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// Caps are what a provider can do through its API.
type Caps struct {
	Records  bool `json:"records"`  // A records (route add's DNS step, removal)
	Proxy    bool `json:"proxy"`    // a proxied (orange cloud) record
	OriginCA bool `json:"originCA"` // Cloudflare Origin CA certificates
	DNS01    bool `json:"dns01"`    // TXT records for Let's Encrypt DNS-01
}

// Record is one DNS record as NgiTool reads it.
type Record struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"` // fully qualified
	Content string `json:"content"`
	Proxied bool   `json:"proxied,omitempty"`
	TTL     int    `json:"ttl,omitempty"`
}

// Upsert results.
const (
	Created   = "created"
	Updated   = "updated"
	Unchanged = "unchanged"
)

// Provider is one DNS account's API. zone is what FindZone returned.
type Provider interface {
	Kind() string
	Caps() Caps
	Verify(ctx context.Context) error
	// Zones are the zones the account can see.
	Zones(ctx context.Context) ([]model.Zone, error)
	// FindZone is the zone host lives in, by longest suffix; nil when
	// the account has none.
	FindZone(ctx context.Context, host string) (*model.Zone, error)
	// Records are the A, AAAA and CNAME records of name.
	Records(ctx context.Context, zone model.Zone, name string) ([]Record, error)
	// UpsertA points name at ip; it refuses to replace a CNAME.
	UpsertA(ctx context.Context, zone model.Zone, name, ip string, proxied bool) (string, error)
	// DeleteRecords removes the A and AAAA records of name.
	DeleteRecords(ctx context.Context, zone model.Zone, name string) (int, error)
	// SetTXT adds value to the TXT records of name (others stay);
	// DeleteTXT removes exactly that value.
	SetTXT(ctx context.Context, zone model.Zone, name, value string) error
	DeleteTXT(ctx context.Context, zone model.Zone, name, value string) error
}

// ScopeChecker is a provider that can say which of its capabilities the
// token lacks (doctor). Each string names one.
type ScopeChecker interface {
	MissingScopes(ctx context.Context) []string
}

// Field is a secret a kind needs.
type Field struct {
	Key   string // in the secret file
	Label string // what to ask for
}

// Kind is a registered provider kind.
type Kind struct {
	Name    string
	Label   string
	Caps    Caps
	Secrets []Field
	// Scopes is what the token needs, in the provider's own words.
	Scopes string
	New    func(s Secret) Provider
}

var kinds = map[string]Kind{}

// Register adds a kind; drivers call it from init().
func Register(k Kind) { kinds[k.Name] = k }

// Kinds are every registered kind, by name.
func Kinds() []Kind {
	out := make([]Kind, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// KindOf returns the registered kind name, or an error naming them all.
func KindOf(name string) (Kind, error) {
	if k, ok := kinds[name]; ok {
		return k, nil
	}
	var names []string
	for _, k := range Kinds() {
		names = append(names, k.Name)
	}
	return Kind{}, fmt.Errorf("unknown DNS provider %q — one of: %s", name, strings.Join(names, ", "))
}

// New is a provider for kind with secret.
func New(kind string, s Secret) (Provider, error) {
	k, err := KindOf(kind)
	if err != nil {
		return nil, err
	}
	return k.New(s), nil
}

// ── errors ──────────────────────────────────────────────────────────────────

// Error is a provider refusal or an unreachable API.
type Error struct {
	Provider string
	Msg      string
	Status   int // the HTTP status, when the API answered
}

func (e *Error) Error() string { return e.Provider + ": " + e.Msg }

// ManualRecord is one record the user creates or deletes by hand.
type ManualRecord struct {
	Action string `json:"action"` // create or delete
	Type   string `json:"type"`
	Name   string `json:"name"`
	Value  string `json:"value"`
	TTL    int    `json:"ttl"`
}

func (r ManualRecord) String() string {
	return r.Action + " " + r.Type + " " + r.Name + " " + strconv.Quote(r.Value) + " (TTL " + strconv.Itoa(r.TTL) + ")"
}

// ByHand is the manual provider's answer: nothing was changed, these
// records must be made by hand.
type ByHand struct{ Records []ManualRecord }

func (b *ByHand) Error() string {
	var l []string
	for _, r := range b.Records {
		l = append(l, r.String())
	}
	return "no DNS API — by hand: " + strings.Join(l, "; ")
}

// AsByHand returns the records of a ByHand error.
func AsByHand(err error) (*ByHand, bool) {
	var b *ByHand
	ok := errors.As(err, &b)
	return b, ok
}

// ── helpers ─────────────────────────────────────────────────────────────────

// Suffixes are host, then each parent with at least two labels:
// a.b.example.com, b.example.com, example.com.
func Suffixes(host string) []string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimPrefix(host, "*.")), ".")
	labels := strings.Split(host, ".")
	var out []string
	for i := 0; i < len(labels)-1; i++ {
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}

// Relative is name inside zone: "@" for the apex, "www" for www.zone.
func Relative(name, zone string) string {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	if name == zone {
		return "@"
	}
	return strings.TrimSuffix(name, "."+zone)
}

// Absolute is the fully qualified name of a relative one.
func Absolute(rel, zone string) string {
	if rel == "@" || rel == "" {
		return zone
	}
	if strings.HasSuffix(rel, "."+zone) || rel == zone {
		return rel
	}
	return rel + "." + zone
}

// ChallengeName is the TXT record DNS-01 validates domain with.
func ChallengeName(domain string) string {
	return "_acme-challenge." + strings.TrimPrefix(domain, "*.")
}
