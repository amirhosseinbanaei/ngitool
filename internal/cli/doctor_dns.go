package cli

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/edge"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// The "DNS & certificates" doctor group (prompt 6).
const groupDNS = "DNS & certificates"

// checkDNSAccounts verifies every account's token and the scopes its
// capabilities need (a Cloudflare token without SSL and Certificates
// cannot make Origin CA certificates).
func checkDNSAccounts(ctx context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	accts := e.accounts(ctx, st, false)
	if len(accts) == 0 {
		return CheckResult{Status: ui.StatusOK, Detail: "none yet", Fix: ""}
	}
	var bad, lacking []string
	fix := ""
	for _, a := range accts {
		r := verifyAccount(ctx, a)
		switch {
		case !r.OK:
			bad = append(bad, r.Name+": "+r.Error)
			fix = "rotate it: ngitool dns account edit " + firstNonEmpty(a.Name, "<name>") + " --token-file FILE"
		case len(r.Missing) > 0:
			lacking = append(lacking, r.Name+" lacks "+strings.Join(r.Missing, "; "))
		}
	}
	switch {
	case len(bad) > 0:
		return CheckResult{ui.StatusFail, strings.Join(append(bad, lacking...), " · "), fix}
	case len(lacking) > 0:
		return CheckResult{ui.StatusWarn, strings.Join(lacking, " · "), "give the token the missing permission in the provider's dashboard (docs/dns-providers.md)"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: strconv.Itoa(len(accts)) + " " + either(len(accts), "account", "accounts") + " verified"}
}

// checkZoneOwners finds domains no saved account owns.
func checkZoneOwners(_ context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	var none []string
	for _, d := range st.Domains {
		if d.Account == "" || st.DNSAccount(d.Account) == nil {
			none = append(none, d.Name)
		}
	}
	if len(none) > 0 {
		return CheckResult{ui.StatusWarn, strings.Join(none, ", ") + " without a DNS account", "ngitool domain edit <zone> --account NAME (ngitool dns zones shows who sees what)"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: strconv.Itoa(len(st.Domains)) + " " + either(len(st.Domains), "domain", "domains") + " with an account"}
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

// checkSecretsMount: edge stacks whose certbot still mounts only
// cloudflare.ini (EDGE-07).
func checkSecretsMount(_ context.Context, e *env) CheckResult {
	st, err := model.Load(e.paths)
	if err != nil {
		return CheckResult{ui.StatusFail, err.Error(), ""}
	}
	var old []string
	for _, ed := range st.Edges {
		if edge.SecretsMount(ed.Dir) == "file" {
			old = append(old, ed.Dir)
		}
	}
	if len(old) > 0 {
		return CheckResult{ui.StatusWarn, "certbot mounts only secrets/cloudflare.ini in " + strings.Join(old, ", "), "ngitool edge up --dir " + old[0] + " (EDGE-07)"}
	}
	return CheckResult{Status: ui.StatusOK, Detail: strconv.Itoa(len(st.Edges)) + " edge " + either(len(st.Edges), "stack", "stacks") + " on the secrets/ mount"}
}
