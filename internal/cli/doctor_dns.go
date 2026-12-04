package cli

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/dnshost"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// The "DNS & certificates" doctor group.
const groupDNS = "DNS & certificates"

// checkDomains compares each domain's DNS host, as recorded, with the one
// its public NS records name, and finds routes whose certificate cannot
// work with how their record is set: an Origin CA certificate is trusted
// only by Cloudflare's proxy (CERT-03).
func checkDomains(ctx context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	var bad, warn []string
	fix := ""
	for _, r := range st.Routes {
		if r.TLS == nil {
			continue
		}
		c := st.Cert(r.Instance, r.TLS.Name)
		if c == nil || c.Kind != certs.Origin {
			continue
		}
		d := st.Domain(certs.DomainOf(r.Host, st.DomainNames()))
		if r.DNS == model.DNSOnly || (d != nil && d.DNS != "" && d.DNS != dnshost.Cloudflare) {
			bad = append(bad, r.ID+" uses Origin CA but is not behind Cloudflare's proxy")
			fix = "ngitool route edit " + r.ID + " (a Let's Encrypt certificate), or turn the orange cloud on (CERT-03)"
		}
	}
	for _, d := range st.Domains {
		res := dnshost.Detect(ctx, d.Name)
		switch {
		case res.Err != "":
			warn = append(warn, d.Name+": "+res.Err)
		case d.DNS == "":
			warn = append(warn, d.Name+" has no DNS host recorded (its NS: "+dnshost.Label(res.Host)+")")
			if fix == "" {
				fix = "ngitool domain edit " + d.Name + " --dns " + res.Host
			}
		case res.Host != d.DNS:
			warn = append(warn, d.Name+" is recorded on "+dnshost.Label(d.DNS)+" but its NS records are "+dnshost.Label(res.Host)+" ("+strings.Join(res.NS, ", ")+")")
			if fix == "" {
				fix = "ngitool domain edit " + d.Name + " --dns " + res.Host
			}
		}
	}
	switch {
	case len(bad) > 0:
		return CheckResult{ui.StatusFail, strings.Join(append(bad, warn...), " · "), fix}
	case len(warn) > 0:
		return CheckResult{ui.StatusWarn, strings.Join(warn, " · "), fix}
	}
	return CheckResult{Status: ui.StatusOK, Detail: strconv.Itoa(len(st.Domains)) + " " + either(len(st.Domains), "domain", "domains") + " on the DNS host recorded for " + either(len(st.Domains), "it", "them")}
}

// checkZoneCertUse finds routes whose zone has a zone certificate on
// their instance but which still use a per-host one.
func checkZoneCertUse(_ context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	var per []string
	for _, r := range st.Routes {
		if r.TLS == nil {
			continue
		}
		d := st.Domain(certs.DomainOf(r.Host, st.DomainNames()))
		if d == nil || r.TLS.Name == d.Certs.Origin || r.TLS.Name == d.Certs.Public {
			continue
		}
		for _, name := range []string{d.Certs.Origin, d.Certs.Public} {
			if c := st.Cert(r.Instance, name); name != "" && c != nil && coversAll(c.Names, r.Names()) {
				per = append(per, r.ID)
				break
			}
		}
	}
	if len(per) > 0 {
		return CheckResult{ui.StatusWarn, strconv.Itoa(len(per)) + " " + either(len(per), "route uses", "routes use") + " a per-host certificate although the zone has one: " + strings.Join(per[:min(4, len(per))], ", "),
			"ngitool cert consolidate --dry-run, then without --dry-run (CERT-08)"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: "every route of a zone with a zone certificate uses it"}
}

// checkCertExpiry: certificates that expire within 21 days, or have.
func checkCertExpiry(_ context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	now := time.Now()
	var soon, gone []string
	for _, c := range st.Certs {
		info, err := certs.InspectFile(c.HostCert)
		if err != nil {
			continue
		}
		switch d := info.DaysLeft(now); {
		case d < 0:
			gone = append(gone, c.Name)
		case d < 21:
			soon = append(soon, c.Name+" ("+strconv.Itoa(d)+"d)")
		}
	}
	switch {
	case len(gone) > 0:
		return CheckResult{ui.StatusFail, "expired: " + strings.Join(gone, ", ") + " " + strings.Join(soon, ", "), "ngitool cert renew --force, or issue again (CERT-02)"}
	case len(soon) > 0:
		return CheckResult{ui.StatusWarn, "within 21 days: " + strings.Join(soon, ", "), "ngitool cert renew (certbot also tries every 12h; see why it did not: ngitool certbot certificates) (CERT-02)"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: strconv.Itoa(len(st.Certs)) + " " + either(len(st.Certs), "certificate", "certificates") + ", none expiring within 21 days"}
}
