// Package dnshost tells which DNS host a domain is on, from its public NS
// records: no account, no token, nothing but a DNS lookup. NgiTool never
// changes DNS records; it only needs to know whether a domain is on
// Cloudflare (whose proxy makes an Origin CA certificate the right one) or
// somewhere else (a certificate browsers trust: Let's Encrypt).
package dnshost

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"
)

// Host is a DNS host NgiTool knows by name.
type Host struct {
	Key   string // cloudflare, digitalocean, … or other
	Label string
	// suffixes of its name servers
	ns []string
}

// Other is any DNS host not in Hosts.
const Other = "other"

// Cloudflare is the one host whose proxy changes the certificate.
const Cloudflare = "cloudflare"

// Hosts are the DNS hosts recognised from name servers, Cloudflare first.
var Hosts = []Host{
	{Key: Cloudflare, Label: "Cloudflare", ns: []string{".ns.cloudflare.com"}},
	{Key: "digitalocean", Label: "DigitalOcean", ns: []string{".digitalocean.com"}},
	{Key: "hetzner", Label: "Hetzner", ns: []string{".ns.hetzner.com", ".ns.hetzner.de", ".your-server.de", ".first-ns.de", ".second-ns.de", ".second-ns.com"}},
	{Key: "route53", Label: "AWS Route 53", ns: []string{".awsdns-"}},
	{Key: "google", Label: "Google Cloud DNS", ns: []string{".googledomains.com", ".google.com"}},
	{Key: "azure", Label: "Azure DNS", ns: []string{".azure-dns.com", ".azure-dns.net", ".azure-dns.org", ".azure-dns.info"}},
	{Key: "godaddy", Label: "GoDaddy", ns: []string{".domaincontrol.com"}},
	{Key: "namecheap", Label: "Namecheap", ns: []string{".registrar-servers.com"}},
	{Key: "porkbun", Label: "Porkbun", ns: []string{".porkbun.com"}},
	{Key: "ovh", Label: "OVHcloud", ns: []string{".ovh.net", ".ovh.ca"}},
	{Key: "vercel", Label: "Vercel", ns: []string{".vercel-dns.com"}},
	{Key: "linode", Label: "Linode / Akamai", ns: []string{".linode.com"}},
	{Key: "vultr", Label: "Vultr", ns: []string{".vultr.com"}},
	{Key: "arvancloud", Label: "ArvanCloud", ns: []string{".arvancdn.ir", ".arvancdn.com", ".arvancloud.ir"}},
	{Key: Other, Label: "Another DNS host"},
}

// Known reports whether key is one of Hosts.
func Known(key string) bool {
	for _, h := range Hosts {
		if h.Key == key {
			return true
		}
	}
	return false
}

// Keys are every host key, for usage messages.
func Keys() []string {
	out := make([]string, 0, len(Hosts))
	for _, h := range Hosts {
		out = append(out, h.Key)
	}
	return out
}

// Label is the name of key ("" stays "").
func Label(key string) string {
	for _, h := range Hosts {
		if h.Key == key {
			return h.Label
		}
	}
	return key
}

// FromNS is the host whose name servers these are; Other when none
// matches, "" when ns is empty.
func FromNS(ns []string) string {
	if len(ns) == 0 {
		return ""
	}
	for _, h := range Hosts {
		for _, n := range ns {
			n = "." + strings.TrimSuffix(strings.ToLower(n), ".")
			for _, s := range h.ns {
				if strings.Contains(n, s) && (strings.HasSuffix(n, s) || strings.HasSuffix(s, "-")) {
					return h.Key
				}
			}
		}
	}
	return Other
}

// Result is one lookup.
type Result struct {
	Domain string   `json:"domain"` // the name that has the NS records
	Host   string   `json:"host"`   // a Hosts key, "" when unknown
	NS     []string `json:"ns,omitempty"`
	Err    string   `json:"error,omitempty"`
}

// LookupNS is the resolver's NS lookup; tests replace it.
var LookupNS = func(ctx context.Context, name string) ([]string, error) {
	nss, err := net.DefaultResolver.LookupNS(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(nss))
	for _, n := range nss {
		out = append(out, strings.TrimSuffix(strings.ToLower(n.Host), "."))
	}
	return out, nil
}

// Detect looks up the NS records of domain (and, when it has none, of each
// parent with two or more labels) and names their host. It never returns
// an error: a failed lookup is Result.Err.
func Detect(ctx context.Context, domain string) Result {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimPrefix(domain, "*.")), ".")
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	labels := strings.Split(domain, ".")
	var last error
	for i := 0; i < len(labels)-1; i++ {
		name := strings.Join(labels[i:], ".")
		ns, err := LookupNS(ctx, name)
		if err != nil {
			last = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if len(ns) > 0 {
			sort.Strings(ns)
			return Result{Domain: name, Host: FromNS(ns), NS: ns}
		}
	}
	r := Result{Domain: domain}
	if last != nil {
		r.Err = shortErr(last)
	} else {
		r.Err = "no NS records"
	}
	return r
}

func shortErr(err error) string {
	var de *net.DNSError
	if e, ok := err.(*net.DNSError); ok {
		de = e
	}
	switch {
	case de != nil && de.IsNotFound:
		return "the domain does not exist in public DNS"
	case de != nil && de.IsTimeout:
		return "DNS lookup timed out"
	case de != nil:
		return de.Err
	}
	return err.Error()
}
