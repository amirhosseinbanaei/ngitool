package cli

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/dnshost"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// One certificate per zone: every host of example.com is served by the
// zone's certificate — apex and *.example.com — of the trust it needs:
// origin (Cloudflare Origin CA, only behind Cloudflare's proxy, imported
// from the dashboard) or public (an imported wildcard). Without one, hosts
// keep per-host Let's Encrypt HTTP-01 certificates.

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

// canIssue says why a zone certificate of trust cannot be made on h's
// instance, or "". An Origin CA one is imported from Cloudflare's
// dashboard (on a terminal, or files); a public one would be a Let's
// Encrypt wildcard, which needs DNS-01 and so a DNS API NgiTool does not
// use: per-host HTTP-01 certificates stay, or one is imported (custom).
func canIssue(trust string) string {
	if trust == model.TrustOrigin {
		if !ui.CanPrompt() {
			return "an Origin CA certificate is pasted on a terminal, or imported: ngitool cert add <zone> --wildcard --kind origin --cert-file F --key-file F"
		}
		return ""
	}
	return "a browser-trusted wildcard needs Let's Encrypt DNS-01, which NgiTool does not do (no DNS credentials) — hosts keep per-host Let's Encrypt certificates, or import one: ngitool cert add <zone> --wildcard --kind custom"
}

// zoneCertResult is what zoneCert found or made.
type zoneCertResult struct {
	Cert     *model.Cert
	Zone     string
	Trust    string
	New      bool // made now (its files are new)
	Reissued bool // made again under its name with more names
	Adopted  bool // an existing certificate became the zone's
	Planned  bool // dry run: the entry NgiTool would import, no files
}

// zoneCert returns the zone certificate of trust on h's instance that
// covers hosts: the recorded one, an existing one that covers the zone
// (adopted), or — unless reuseOnly — a new one (an Origin CA certificate
// imported from Cloudflare's dashboard). nil, "" when none exists and
// reuseOnly; nil, reason when none can be made.
func (e *env) zoneCert(ctx context.Context, st *model.State, h *certHome, zone, trust string, hosts []string, reuseOnly, dryRun bool) (*zoneCertResult, string, error) {
	inst := h.instance.ID
	name := ""
	if d := st.Domain(zone); d != nil {
		name = d.Certs.Of(trust)
	}
	var cur *model.Cert
	if name != "" {
		cur = st.Cert(inst, name)
		if cur != nil && coversAll(cur.Names, hosts) {
			return &zoneCertResult{Cert: cur, Zone: zone, Trust: trust}, "", nil
		}
	}
	want := zoneNames(zone, hosts)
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
			return &zoneCertResult{Cert: &c, Zone: zone, Trust: trust, Adopted: true}, "", nil
		}
	}
	if reuseOnly {
		return nil, "", nil
	}
	if why := canIssue(trust); why != "" {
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
			base = zoneCertName(zone, trust)
		}
		name = h.freeCertName(st, base)
	}
	kind := certs.Origin
	verb := "Import"
	if reissue {
		verb = "Replace"
	}
	ui.Plan(verb+" the zone certificate of "+zone, [][2]string{{"Name", name}, {"Kind", certs.Label(kind, "")}, {"Names", strings.Join(names, ", ")},
		{"Files", h.files(kind, name).Cert}})
	if reissue {
		ui.Hint("every route using " + name + " picks up the new names in the same apply (CERT-07)")
	}
	if dryRun {
		f := h.files(kind, name)
		return &zoneCertResult{Cert: &model.Cert{Name: name, Instance: inst, Kind: kind, Names: names, Cert: f.CertIn, Key: f.KeyIn, HostCert: f.Cert, HostKey: f.Key},
			Zone: zone, Trust: trust, Planned: true}, "", nil
	}
	c, err := e.issue(ctx, st, h, issueReq{Kind: kind, Name: name, Names: names, Expand: reissue})
	if err != nil {
		return nil, "", err
	}
	if !coversAll(c.Names, hosts) {
		_ = e.removeCertFiles(ctx, h, *c)
		return nil, "", errors.New("the certificate covers " + strings.Join(c.Names, ", ") + " — make one for " + strings.Join(names, ", "))
	}
	if reissue {
		c.AOP = cur.AOP
		c.Added = firstNonEmpty(cur.Added, c.Added)
	}
	return &zoneCertResult{Cert: c, Zone: zone, Trust: trust, New: !reissue, Reissued: reissue}, "", nil
}

// recordZoneCert puts a zone certificate into next: the certificate entry
// (when new or reissued), the domain's pointer (the domain is created when
// missing, on dns when that is not ""), and — reissued — every route of
// the instance using it gets the new names, keeping its own AOP.
func recordZoneCert(next *model.State, res *zoneCertResult, dns string) {
	c := *res.Cert
	if res.New || res.Reissued || res.Planned {
		next.RemoveCert(c.Instance, c.Name)
		next.Certs = append(next.Certs, c)
	}
	recordDomain(next, res.Zone, dns, c.Instance)
	d := next.Domain(res.Zone)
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

// wantsOrigin says whether a route's host sits behind Cloudflare's proxy:
// proxied, or on a Cloudflare domain with the mode not given.
func wantsOrigin(r *model.Route, dns string) bool {
	switch r.DNS {
	case model.DNSProxied:
		return true
	case model.DNSOnly:
		return false
	}
	return dns == dnshost.Cloudflare
}

// zoneCertForRoute is route add's default certificate (CERT-06): the zone
// certificate of the host's domain, reused silently when it covers the
// host (an Origin CA one behind Cloudflare's proxy, else a public one).
// false when the zone has none: the wizard asks, and an Origin CA
// certificate imported there becomes the zone's.
func (e *env) zoneCertForRoute(ctx context.Context, o *routeOpts, st *model.State, in *discover.Instance, d *draft) (bool, error) {
	r := &d.route
	if r.Path != "" {
		for _, x := range st.Routes {
			if x.Host == r.Host && x.Instance == in.ID && x.TLS != nil {
				return false, nil // the host's server already has its certificate
			}
		}
	}
	if d.zoneName == "" {
		return false, nil
	}
	h, err := e.homeOf(ctx, st, in)
	if err != nil {
		return false, err
	}
	hosts := r.Names()
	trusts := []string{model.TrustPublic}
	if wantsOrigin(r, d.dnsHost) {
		trusts = []string{model.TrustOrigin, model.TrustPublic}
	}
	var res *zoneCertResult
	for _, t := range trusts {
		if res, _, err = e.zoneCert(ctx, st, h, d.zoneName, t, hosts, true, o.dryRun); err != nil || res != nil {
			break
		}
	}
	if err != nil || res == nil {
		return false, err
	}
	r.TLS = res.Cert.TLS()
	d.zone = res
	what := "zone certificate of " + d.zoneName + ", " + res.Trust
	if res.Adopted {
		what += ", now the zone's"
	}
	ui.Plain(ui.OK(ui.SymOK) + " " + ui.Bold("Certificate") + ui.Muted(" › ") + ui.Accent(res.Cert.Name) + ui.Muted(" ("+what+")"))
	return true, nil
}
