package cli

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// One certificate per zone (prompt 6): every host of example.com is
// served by the zone's certificate — apex and *.example.com — of the trust
// it needs: origin (Cloudflare Origin CA, only behind Cloudflare's proxy)
// or public (Let's Encrypt DNS-01 through the zone's DNS account). A
// zone whose DNS has no API (manual) cannot get a wildcard: its hosts keep
// per-host HTTP-01 certificates.

// zoneCertName is the certificate name of a zone's certificate.
func zoneCertName(zone, trust string) string {
	if trust == model.TrustOrigin {
		return zone + "-zone-origin"
	}
	return zone + "-zone"
}

// trustOf is the trust a certificate kind gives: "" for self-signed.
func trustOf(kind string) string {
	switch kind {
	case certs.Origin:
		return model.TrustOrigin
	case certs.LetsEncrypt, certs.Custom:
		return model.TrustPublic
	}
	return ""
}

// zoneNames are the names a zone certificate needs to cover hosts: the
// apex and *.zone, plus *.<parent> for hosts two or more levels down
// (wildcards cover one level, CERT-04/CERT-07).
func zoneNames(zone string, hosts []string) []string {
	out := []string{zone, "*." + zone}
	seen := map[string]bool{zone: true, "*." + zone: true}
	for _, h := range hosts {
		if h == zone || !strings.HasSuffix(h, "."+zone) || certs.DepthBelow(h, zone) <= 1 {
			continue
		}
		w := "*." + h[strings.Index(h, ".")+1:]
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

func coversAll(names, hosts []string) bool {
	for _, h := range hosts {
		if !model.Covers(names, h) {
			return false
		}
	}
	return true
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range append(append([]string{}, a...), b...) {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// canIssue says whether a zone certificate of trust can be made for an
// instance through acct, or why not.
func canIssue(acct *dnsAcct, h *certHome, trust string) string {
	if acct == nil {
		return "no DNS account sees the zone"
	}
	caps := acct.caps()
	switch trust {
	case model.TrustOrigin:
		if !caps.OriginCA {
			return "Origin CA needs a Cloudflare account (" + acct.label() + " is " + acct.Kind + ")"
		}
	default:
		switch {
		case !caps.DNS01:
			return acct.label() + " (" + acct.Kind + ") has no DNS API: no wildcard without DNS-01 — per-host HTTP-01 certificates stay"
		case h.ed == nil:
			return "Let's Encrypt DNS-01 runs from the edge stack's certbot"
		case h.noLetsEncrypt != "":
			return h.noLetsEncrypt
		}
	}
	return ""
}

// zoneCertResult is what zoneCert found or made.
type zoneCertResult struct {
	Cert     *model.Cert
	Zone     string
	Trust    string
	New      bool // issued now (its files are new)
	Reissued bool // issued again under its name with more names
	Adopted  bool // an existing certificate became the zone's
	Planned  bool // dry run: the entry NgiTool would issue, no files
}

// zoneCert returns the zone certificate of trust on h's instance that
// covers hosts: the recorded one, an existing one that covers the zone
// (adopted), or — unless reuseOnly — a new or reissued one. nil, "" when
// none exists and reuseOnly; nil, reason when none can be issued.
func (e *env) zoneCert(ctx context.Context, st *model.State, h *certHome, acct *dnsAcct, zone *model.Zone, trust string, hosts []string, reuseOnly, dryRun bool) (*zoneCertResult, string, error) {
	inst := h.instance.ID
	name := ""
	if d := st.Domain(zone.Name); d != nil {
		name = d.Certs.Of(trust)
	}
	var cur *model.Cert
	if name != "" {
		cur = st.Cert(inst, name)
		if cur != nil && coversAll(cur.Names, hosts) {
			return &zoneCertResult{Cert: cur, Zone: zone.Name, Trust: trust}, "", nil
		}
	}
	want := zoneNames(zone.Name, hosts)
	if cur == nil {
		var cands []model.Cert
		for _, c := range st.Certs {
			if c.Instance == inst && trustOf(c.Kind) == trust && coversAll(c.Names, append(append([]string{}, want...), hosts...)) {
				cands = append(cands, c)
			}
		}
		sort.SliceStable(cands, func(i, j int) bool { return len(cands[i].Names) < len(cands[j].Names) })
		if len(cands) > 0 {
			c := cands[0]
			return &zoneCertResult{Cert: &c, Zone: zone.Name, Trust: trust, Adopted: true}, "", nil
		}
	}
	if reuseOnly {
		return nil, "", nil
	}
	if why := canIssue(acct, h, trust); why != "" {
		return nil, why, nil
	}
	reissue := cur != nil
	names := want
	if reissue {
		names = union(cur.Names, want)
	}
	if !reissue {
		base := name
		if base == "" || st.Cert(inst, base) != nil {
			base = zoneCertName(zone.Name, trust)
		}
		name = h.freeCertName(st, base)
	}
	kind, ch := certs.Origin, ""
	if trust == model.TrustPublic {
		kind, ch = certs.LetsEncrypt, certs.DNS01
	}
	verb := "Issue"
	if reissue {
		verb = "Reissue"
	}
	ui.Plan(verb+" the zone certificate of "+zone.Name, [][2]string{{"Name", name}, {"Kind", certs.Label(kind, ch)}, {"Names", strings.Join(names, ", ")},
		{"DNS account", acct.label() + ui.Muted(" ("+acct.Kind+")")}, {"Files", h.files(kind, name).Cert}})
	if reissue {
		ui.Hint("every route using " + name + " picks up the new names in the same apply (CERT-07)")
	}
	if dryRun {
		f := h.files(kind, name)
		return &zoneCertResult{Cert: &model.Cert{Name: name, Instance: inst, Kind: kind, Challenge: ch, Names: names, Cert: f.CertIn, Key: f.KeyIn, HostCert: f.Cert, HostKey: f.Key},
			Zone: zone.Name, Trust: trust, Planned: true}, "", nil
	}
	if ok, err := ui.Sure(e.yes, verb+" it now?", "one certificate for every host of "+zone.Name+" (CERT-06)"); err != nil || !ok {
		if err == nil {
			err = errCancelled
		}
		return nil, "", err
	}
	c, err := e.issue(ctx, st, h, issueReq{Kind: kind, Challenge: ch, Name: name, Names: names, Acct: acct, Zone: zone, Expand: reissue})
	if err != nil {
		return nil, "", err
	}
	if reissue {
		c.AOP = cur.AOP
		c.Added = firstNonEmpty(cur.Added, c.Added)
	}
	return &zoneCertResult{Cert: c, Zone: zone.Name, Trust: trust, New: !reissue, Reissued: reissue}, "", nil
}

// recordZoneCert puts a zone certificate into next: the certificate entry
// (when new or reissued), the domain's pointer (the domain is created when
// missing), and — reissued — every route of the instance using it gets
// the new names, keeping its own AOP.
func recordZoneCert(next *model.State, res *zoneCertResult, acct *dnsAcct, zone *model.Zone) {
	c := *res.Cert
	if res.New || res.Reissued || res.Planned {
		next.RemoveCert(c.Instance, c.Name)
		next.Certs = append(next.Certs, c)
	}
	d := next.Domain(res.Zone)
	if d == nil {
		nd := model.Domain{Name: res.Zone, Instance: c.Instance, Added: model.Now(time.Now())}
		if zone != nil && zone.ID != "" {
			z := *zone
			nd.Zone = &z
		}
		if acct != nil && acct.implicit == "" {
			nd.Account = acct.Name
		}
		next.Domains = append(next.Domains, nd)
		d = &next.Domains[len(next.Domains)-1]
	}
	d.Certs.Set(res.Trust, c.Name)
	if res.Reissued {
		for i := range next.Routes {
			r := &next.Routes[i]
			if r.Instance == c.Instance && r.TLS != nil && r.TLS.Name == c.Name {
				aop := r.TLS.AOP
				r.TLS = c.TLS()
				r.TLS.AOP = aop
			}
		}
	}
}

// isProxied says whether a host sits behind the provider's proxy: the
// route's DNS mode, else (skip or unset) its current record.
func isProxied(ctx context.Context, acct *dnsAcct, zone *model.Zone, r *model.Route) bool {
	switch r.DNS {
	case model.DNSProxied:
		return true
	case model.DNSOnly:
		return false
	}
	if acct == nil || zone == nil || !acct.caps().Proxy {
		return false
	}
	p, err := acct.provider()
	if err != nil {
		return false
	}
	rs, err := p.Records(ctx, *zone, r.Host)
	if err != nil {
		return false
	}
	for _, x := range rs {
		if x.Proxied {
			return true
		}
	}
	return false
}

// zoneCertForRoute is route add's default certificate (CERT-06): the zone
// certificate of the host's zone, reused silently when it covers the
// host, else issued (or reissued with *.<sub> for deeper hosts). false
// when the zone cannot have one: the wizard goes on as before.
func (e *env) zoneCertForRoute(ctx context.Context, o *routeOpts, st *model.State, in *discover.Instance, d *draft) (bool, error) {
	r := &d.route
	acct, zone := d.owner, d.ownerZone
	if acct == nil && r.Path != "" {
		for _, x := range st.Routes {
			if x.Host == r.Host && x.Instance == in.ID && x.TLS != nil {
				return false, nil // the host's server already has its certificate
			}
		}
		var err error
		if acct, zone, err = e.zoneOwner(ctx, st, r.Host, o.account); err != nil {
			return false, err
		}
		d.owner, d.ownerZone = acct, zone
	}
	if acct == nil || zone == nil {
		return false, nil
	}
	h, err := e.homeOf(ctx, st, in)
	if err != nil {
		return false, err
	}
	hosts := r.Names()
	trusts := []string{model.TrustPublic}
	if isProxied(ctx, acct, zone, r) {
		trusts = []string{model.TrustOrigin, model.TrustPublic}
	}
	var res *zoneCertResult
	for _, t := range trusts {
		if res, _, err = e.zoneCert(ctx, st, h, acct, zone, t, hosts, true, o.dryRun); err != nil || res != nil {
			break
		}
	}
	var whys []string
	if err == nil && res == nil {
		for _, t := range trusts {
			var why string
			if res, why, err = e.zoneCert(ctx, st, h, acct, zone, t, hosts, false, o.dryRun); err != nil || res != nil {
				break
			}
			whys = append(whys, t+": "+why)
		}
	}
	if err != nil {
		return false, err
	}
	if res == nil {
		ui.Info("no zone certificate for " + zone.Name + " — " + strings.Join(whys, "; "))
		return false, nil
	}
	r.TLS = res.Cert.TLS()
	d.zone = res
	if res.New {
		d.issued, d.home = res.Cert, h
	}
	what := "zone certificate of " + zone.Name + ", " + res.Trust
	switch {
	case res.Planned:
		what += ", dry run: not issued"
	case res.Adopted:
		what += ", now the zone's"
	case res.Reissued:
		what += ", reissued with " + strings.Join(res.Cert.Names, ", ")
	case res.New:
		what += ", new"
	}
	ui.Plain(ui.OK(ui.SymOK) + " " + ui.Bold("Certificate") + ui.Muted(" › ") + ui.Accent(res.Cert.Name) + ui.Muted(" ("+what+")"))
	return true, nil
}
