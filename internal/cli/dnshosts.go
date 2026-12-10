package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/dnshost"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// NgiTool keeps no DNS credentials and never changes a DNS record. It only
// needs to know where a domain's DNS is — Cloudflare or somewhere else —
// because that decides the certificate: behind Cloudflare's proxy (the
// orange cloud) an Origin CA certificate is enough, everywhere else
// browsers connect straight to nginx and need one they trust (Let's
// Encrypt). The DNS host is detected from the domain's public NS records
// and can always be named by hand (--dns-host, domain edit).

// zoneOf is the domain host belongs to: a recorded domain that is a
// suffix of it (the longest), else its registrable guess.
func zoneOf(st *model.State, host string) string {
	host = strings.TrimPrefix(host, "*.")
	if d := certs.DomainOf(host, st.DomainNames()); d != "" {
		return d
	}
	return certs.GuessDomain(host)
}

// dnsHostFlag checks a --dns-host value.
func dnsHostFlag(v string) error {
	if v == "" || dnshost.Known(v) {
		return nil
	}
	return &UsageError{Msg: "--dns-host is one of: " + strings.Join(dnshost.Keys(), ", ")}
}

// dnsHostOf is the DNS host zone is on: flag, else the domain's record,
// else asked on a terminal (the host its NS records name preselected),
// else the detected one ("" when the lookup failed).
func (e *env) dnsHostOf(ctx context.Context, st *model.State, zone, flag string) (string, error) {
	if err := dnsHostFlag(flag); err != nil {
		return "", err
	}
	if flag != "" {
		return flag, nil
	}
	if d := st.Domain(zone); d != nil && d.DNS != "" {
		return d.DNS, nil
	}
	res := dnshost.Detect(ctx, zone)
	if !ui.CanPrompt() {
		return res.Host, nil
	}
	return askDNSHost(zone, res, "")
}

// askDNSHost is the "Which DNS is <zone> on?" select.
func askDNSHost(zone string, res dnshost.Result, current string) (string, error) {
	note := "its name servers: " + strings.Join(res.NS, ", ")
	if res.Err != "" {
		note = "the NS lookup failed (" + res.Err + ") — pick it by hand"
	}
	var opts []ui.Option
	for _, h := range dnshost.Hosts {
		hint := ""
		switch {
		case h.Key == res.Host:
			hint = "detected from its NS records"
		case h.Key == dnshost.Cloudflare:
			hint = "the orange cloud: Origin CA certificates work"
		case h.Key == dnshost.Other:
			hint = "a registrar or any other DNS"
		}
		opts = append(opts, ui.Option{Value: h.Key, Label: h.Label, Hint: hint})
	}
	def := firstNonEmpty(current, res.Host, dnshost.Other)
	return ui.Select(ui.SelectOpts{Title: "Which DNS is " + zone + " on?", Note: note, Options: opts, Default: def})
}

// recordDomain creates or updates zone in next with its DNS host (an empty
// dns keeps what is there) and, when missing, the instance it serves.
func recordDomain(next *model.State, zone, dns, instance string) {
	if zone == "" {
		return
	}
	d := next.Domain(zone)
	if d == nil {
		next.Domains = append(next.Domains, model.Domain{Name: zone, Instance: instance, DNS: dns, Added: model.Now(time.Now())})
		return
	}
	if dns != "" {
		d.DNS = dns
	}
	if d.Instance == "" {
		d.Instance = instance
	}
}

// dnsReminder prints the record the user makes at the DNS host: NgiTool
// never changes DNS itself.
func dnsReminder(names []string, dns, mode, ip string) {
	if len(names) == 0 {
		return
	}
	target := "this server's IP"
	if ip != "" {
		target = ip
	}
	where := "at your DNS host"
	if dns != "" && dns != dnshost.Other {
		where = "in " + dnshost.Label(dns)
	}
	cloud := ""
	switch {
	case dns == dnshost.Cloudflare && mode == model.DNSProxied:
		cloud = ", proxied (orange cloud)"
	case dns == dnshost.Cloudflare && mode == model.DNSOnly:
		cloud = ", DNS only (grey cloud)"
	}
	need := " needs"
	if len(names) > 1 {
		need = " need"
	}
	ui.Hint("DNS: " + strings.Join(names, " and ") + need + " an A record → " + target + cloud + " " + where + " — NgiTool does not change DNS")
}

// originSteps prints how to make an Origin CA certificate in Cloudflare's
// dashboard, for names (the zone and its wildcard, usually).
func originSteps(zone string, names []string) {
	ui.Info("Create the Origin CA certificate in Cloudflare (no API token needed):")
	for i, s := range []string{
		"dash.cloudflare.com → " + zone + " → SSL/TLS → Origin Server → Create Certificate",
		"keep \"Generate private key and CSR with Cloudflare\" (RSA)",
		"Hostnames: " + strings.Join(names, ", ") + " — one certificate for every host of " + zone,
		"Certificate Validity: 15 years · Key format: PEM → Create",
		"copy the Origin Certificate and the Private Key below (the key is shown only once)",
		"set SSL/TLS → Overview to Full (strict)",
	} {
		ui.Plain("    " + ui.Muted(string(rune('1'+i))+".") + " " + s)
	}
}

// originPEM reads an Origin CA certificate and its key: from --cert-file
// and --key-file, else pasted (or a file path typed) on a terminal after
// the dashboard steps.
func originPEM(rq issueReq) (chain, key []byte, err error) {
	if rq.CertFile != "" || rq.KeyFile != "" {
		if rq.CertFile == "" || rq.KeyFile == "" {
			return nil, nil, &UsageError{Msg: "--cert-file and --key-file go together"}
		}
		if chain, err = os.ReadFile(rq.CertFile); err != nil {
			return nil, nil, err
		}
		key, err = os.ReadFile(rq.KeyFile)
		return chain, key, err
	}
	if !ui.CanPrompt() {
		return nil, nil, &UsageError{Msg: "an Origin CA certificate is made in Cloudflare's dashboard (SSL/TLS → Origin Server): save it and its key, then pass --cert-file and --key-file"}
	}
	zone := certs.GuessDomain(strings.TrimPrefix(rq.Names[0], "*."))
	originSteps(zone, rq.Names)
	read := func(title, begin string, secret bool) ([]byte, error) {
		v, err := ui.Paste(ui.InputOpts{Title: title, Secret: secret, Note: "paste it (" + begin + " … END), or type the path of a file holding it",
			Validate: func(v string) error {
				switch {
				case v == "":
					return errors.New("paste it, or a file path")
				case strings.HasPrefix(v, "-----BEGIN"):
					if !strings.Contains(v, "-----END") {
						return errors.New("the END line is missing — paste all of it")
					}
					return nil
				}
				if _, err := os.Stat(v); err != nil {
					return errors.New("not a PEM block, and no such file")
				}
				return nil
			}})
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(v, "-----BEGIN") {
			return []byte(v + "\n"), nil
		}
		return os.ReadFile(v)
	}
	if chain, err = read("Origin Certificate", "-----BEGIN CERTIFICATE-----", false); err != nil {
		return nil, nil, err
	}
	key, err = read("Private Key", "-----BEGIN PRIVATE KEY-----", true)
	return chain, key, err
}
