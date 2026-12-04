package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/dns"
	"github.com/amirhosseinbanaei/NgiTool/internal/edge"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// dnsAcct is a DNS account as commands use it: a saved one (state.json
// dnsAccounts), or an implicit one that is not saved — $CLOUDFLARE_API_TOKEN,
// or an edge stack's secrets/cloudflare.ini the user did not adopt (yet).
type dnsAcct struct {
	model.DNSAccount
	implicit string // "" for a saved account; else where the token comes from
	stackDir string // the token is this edge stack's secrets/cloudflare.ini
	secret   *dns.Secret
	prov     dns.Provider
}

// label is how the account is named to the user.
func (a *dnsAcct) label() string {
	if a.implicit != "" {
		return a.implicit
	}
	return a.Name
}

func (a *dnsAcct) caps() dns.Caps {
	k, err := dns.KindOf(a.Kind)
	if err != nil {
		return dns.Caps{}
	}
	return k.Caps
}

// token reads the account's secret (never printed).
func (a *dnsAcct) token() (string, error) {
	if a.Kind == "manual" {
		return "", nil
	}
	if a.secret == nil {
		s, err := dns.ReadSecret(a.Secret)
		if err != nil {
			return "", fmt.Errorf("DNS account %s: %w", a.label(), err)
		}
		a.secret = &s
	}
	return a.secret.Token, nil
}

func (a *dnsAcct) provider() (dns.Provider, error) {
	if a.prov != nil {
		return a.prov, nil
	}
	tok, err := a.token()
	if err != nil {
		return nil, err
	}
	p, err := dns.New(a.Kind, dns.Secret{Kind: a.Kind, Token: tok})
	if err != nil {
		return nil, err
	}
	a.prov = p
	return p, nil
}

// dnsMemo is what one run learned about accounts: stacks already offered.
type dnsMemo struct {
	offered map[string]bool
}

var accountNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func checkAccountName(n string) error {
	if !accountNameRE.MatchString(n) {
		return fmt.Errorf("account name %q: lowercase letters, digits and '-', starting with a letter or digit, at most 63", n)
	}
	return nil
}

// secretPath is where a saved account's token file lives.
func (e *env) secretPath(name string) string {
	return filepath.Join(e.paths.Etc, "dns", name+".json")
}

// freeAccountName is base, or base-2 …, unused in st.
func freeAccountName(st *model.State, base string) string {
	return certs.FreeName(base, func(n string) bool { return st.DNSAccount(n) != nil })
}

// accounts are the saved accounts, then the implicit ones whose token no
// saved account already holds. With offer, an edge stack's
// secrets/cloudflare.ini that holds a token is offered as a saved
// cloudflare account first (EDGE-06): asked on a terminal, adopted with
// --yes, otherwise used for this run only.
func (e *env) accounts(ctx context.Context, st *model.State, offer bool) []*dnsAcct {
	var out []*dnsAcct
	tokens := map[string]bool{}
	secrets := map[string]bool{}
	for _, a := range st.DNSAccounts {
		x := &dnsAcct{DNSAccount: a}
		secrets[a.Secret] = true
		if t, err := x.token(); err == nil && t != "" {
			tokens[t] = true
		}
		for _, ed := range st.Edges {
			if a.Secret == (edge.Layout{Dir: ed.Dir}).Token() {
				x.stackDir = ed.Dir
			}
		}
		out = append(out, x)
	}
	for _, ed := range st.Edges {
		ini := edge.Layout{Dir: ed.Dir}.Token()
		tok := edge.ReadToken(ed.Dir)
		if tok == "" || secrets[ini] || tokens[tok] {
			continue
		}
		if offer {
			if a := e.offerStackAccount(ctx, st, ed.Dir); a != nil {
				tokens[tok] = true
				out = append(out, a)
				continue
			}
		}
		tokens[tok] = true
		out = append(out, &dnsAcct{DNSAccount: model.DNSAccount{Kind: "cloudflare", Secret: ini, DefaultProxied: true},
			implicit: ini, stackDir: ed.Dir})
	}
	if tok := os.Getenv("CLOUDFLARE_API_TOKEN"); tok != "" && !tokens[tok] {
		out = append(out, &dnsAcct{DNSAccount: model.DNSAccount{Kind: "cloudflare", DefaultProxied: true},
			implicit: "$CLOUDFLARE_API_TOKEN", secret: &dns.Secret{Kind: "cloudflare", Token: tok}})
	}
	return out
}

// offerStackAccount asks once per run whether an edge stack's
// cloudflare.ini becomes a saved account (its Secret points at the ini,
// nothing is copied). nil when declined or not askable.
func (e *env) offerStackAccount(ctx context.Context, st *model.State, dir string) *dnsAcct {
	if e.dnsReadOnly {
		return nil
	}
	if e.dnsMemo == nil {
		e.dnsMemo = &dnsMemo{offered: map[string]bool{}}
	}
	if e.dnsMemo.offered[dir] {
		return nil
	}
	e.dnsMemo.offered[dir] = true
	ini := edge.Layout{Dir: dir}.Token()
	name := freeAccountName(st, "cloudflare")
	switch {
	case e.yes:
	case ui.CanPrompt():
		ok, err := ui.Confirm("Use the Cloudflare token in "+ini+" as DNS account \""+name+"\"?",
			"NgiTool now keeps DNS accounts by name; the file stays where it is and certbot keeps reading it (EDGE-06)", true)
		if err != nil || !ok {
			return nil
		}
	default:
		return nil
	}
	a := model.DNSAccount{Name: name, Kind: "cloudflare", Label: "edge stack " + dir, Secret: ini, DefaultProxied: true, Added: model.Now(time.Now())}
	err := e.withLock(ctx, true, func() error {
		cur, err := model.Load(e.paths)
		if err != nil {
			return err
		}
		if cur.DNSAccount(a.Name) != nil {
			a.Name = freeAccountName(cur, "cloudflare")
		}
		cur.DNSAccounts = append(cur.DNSAccounts, a)
		return model.Save(e.paths, cur)
	})
	if err != nil {
		ui.Warning("could not save the DNS account: " + err.Error())
		return nil
	}
	st.DNSAccounts = append(st.DNSAccounts, a)
	ui.Done("DNS account " + ui.Bold(a.Name) + ui.Muted(" (cloudflare, token in "+ini+") (EDGE-06)"))
	return &dnsAcct{DNSAccount: a, stackDir: dir}
}

// accountNamed finds a saved account by name among accts.
func accountNamed(accts []*dnsAcct, name string) *dnsAcct {
	for _, a := range accts {
		if a.implicit == "" && a.Name == name {
			return a
		}
	}
	return nil
}

// zoneOwner is the account that owns host's zone, and the zone: the
// domain record's account, else every account with a DNS API is asked
// (FindZone) and a single saved hit is cached in st.Domains. Two accounts
// seeing the zone: asked on a terminal, --account otherwise (CERT-09).
// nil, nil when no account knows the zone.
func (e *env) zoneOwner(ctx context.Context, st *model.State, host, flag string) (*dnsAcct, *model.Zone, error) {
	host = strings.TrimPrefix(host, "*.")
	accts := e.accounts(ctx, st, true)
	d := st.Domain(certs.DomainOf(host, st.DomainNames()))
	if flag != "" {
		a := accountNamed(accts, flag)
		if a == nil {
			return nil, nil, &UsageError{Msg: "no DNS account " + flag + " — see: ngitool dns account ls"}
		}
		if d != nil && d.Account == flag && cachedZoneOK(d.Zone, a) {
			return a, d.Zone, nil
		}
		if !a.caps().Records {
			z := &model.Zone{Name: certs.GuessDomain(host)}
			if d != nil {
				z = &model.Zone{Name: d.Name}
			}
			e.rememberZone(ctx, st, *z, a)
			return a, z, nil
		}
		p, err := a.provider()
		if err != nil {
			return nil, nil, err
		}
		z, err := p.FindZone(ctx, host)
		if err != nil {
			return nil, nil, err
		}
		if z == nil {
			return nil, nil, fmt.Errorf("DNS account %s does not see a zone for %s", flag, host)
		}
		e.rememberZone(ctx, st, *z, a)
		return a, z, nil
	}
	if d != nil && d.Account != "" {
		if a := accountNamed(accts, d.Account); a != nil {
			if cachedZoneOK(d.Zone, a) {
				return a, d.Zone, nil
			}
			if a.caps().Records {
				if p, err := a.provider(); err == nil {
					if z, err := p.FindZone(ctx, host); err == nil && z != nil {
						if z.Name == d.Name {
							e.rememberZone(ctx, st, *z, a)
						}
						return a, z, nil
					}
				}
			}
			return a, &model.Zone{Name: d.Name}, nil
		}
		ui.Warning("domain " + d.Name + " names DNS account " + d.Account + ", which no longer exists — asking every account")
	}
	type hit struct {
		a *dnsAcct
		z *model.Zone
	}
	var hits []hit
	for _, a := range accts {
		if !a.caps().Records {
			continue
		}
		p, err := a.provider()
		if err != nil {
			ui.Warning(err.Error())
			continue
		}
		z, err := p.FindZone(ctx, host)
		if err != nil {
			ui.Warning("DNS account " + a.label() + ": " + err.Error())
			continue
		}
		if z != nil {
			hits = append(hits, hit{a, z})
		}
	}
	if len(hits) == 0 {
		return nil, nil, nil
	}
	// A delegated sub-zone beats its parent.
	sort.SliceStable(hits, func(i, j int) bool { return len(hits[i].z.Name) > len(hits[j].z.Name) })
	var best []hit
	for _, h := range hits {
		if h.z.Name == hits[0].z.Name {
			best = append(best, h)
		}
	}
	pick := best[0]
	if len(best) > 1 {
		var names []string
		for _, h := range best {
			names = append(names, h.a.label())
		}
		if !ui.CanPrompt() {
			return nil, nil, &UsageError{Msg: "zone " + pick.z.Name + " is visible to DNS accounts " + strings.Join(names, ", ") + " — pass --account NAME (CERT-09)"}
		}
		var opts []ui.Option
		for i, h := range best {
			opts = append(opts, ui.Option{Value: fmt.Sprint(i), Label: h.a.label(), Hint: h.a.Kind + " · " + firstNonEmpty(h.a.Label, "")})
		}
		v, err := ui.Select(ui.SelectOpts{Title: "Which DNS account owns " + pick.z.Name + "?", Note: "more than one account sees it (CERT-09); the answer is remembered", Options: opts})
		if err != nil {
			return nil, nil, err
		}
		for i, h := range best {
			if fmt.Sprint(i) == v {
				pick = h
			}
		}
	}
	e.rememberZone(ctx, st, *pick.z, pick.a)
	return pick.a, pick.z, nil
}

// cachedZoneOK reports whether a zone recorded in st.Domains can be used
// with account a as it is. An account with a DNS API needs the zone's ID
// from its own provider (Cloudflare and Hetzner address zones by ID); a
// zone recorded with no ID — under a manual account, or with --force — is
// looked up again instead.
func cachedZoneOK(z *model.Zone, a *dnsAcct) bool {
	if z == nil {
		return false
	}
	return z.ID != "" || !a.caps().Records
}

// rememberZone caches which saved account owns zone in st.Domains (and
// on disk). Implicit accounts are not recorded: they have no name.
func (e *env) rememberZone(ctx context.Context, st *model.State, z model.Zone, a *dnsAcct) {
	if a.implicit != "" || e.dnsReadOnly {
		return
	}
	set := func(s *model.State) bool {
		d := s.Domain(z.Name)
		if d == nil {
			zz := z
			s.Domains = append(s.Domains, model.Domain{Name: z.Name, Zone: &zz, Account: a.Name, Added: model.Now(time.Now())})
			return true
		}
		if d.Account == a.Name && d.Zone != nil && d.Zone.ID == z.ID {
			return false
		}
		// A zone ID belongs to one provider: a zone that moved to another
		// account (or was recorded without an ID) takes the new one.
		d.Account = a.Name
		zz := z
		d.Zone = &zz
		return true
	}
	if !set(st) {
		return
	}
	err := e.withLock(ctx, true, func() error {
		cur, err := model.Load(e.paths)
		if err != nil {
			return err
		}
		if set(cur) {
			return model.Save(e.paths, cur)
		}
		return nil
	})
	if err != nil {
		ui.Warning("could not remember the zone's account: " + err.Error())
	}
}

// printByHand prints records a manual account wants made by hand.
func printByHand(err error) bool {
	b, ok := dns.AsByHand(err)
	if !ok {
		return false
	}
	ui.Info("no DNS API for this zone — make these records at your DNS host:")
	for _, r := range b.Records {
		ui.Plain("    " + ui.Key(r.String()))
	}
	return true
}

// errNoAccount is the hint when no account knows a zone.
func errNoAccount(host string) error {
	return errors.New("no DNS account sees the zone of " + host + "\n" + ui.SymArrow + " add one: ngitool dns account add, then ngitool domain add " + certs.GuessDomain(host) + " --account NAME")
}
