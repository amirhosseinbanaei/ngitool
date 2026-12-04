package dnshost

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestFromNS(t *testing.T) {
	for _, c := range []struct {
		ns   []string
		want string
	}{
		{[]string{"ada.ns.cloudflare.com.", "bob.ns.cloudflare.com"}, Cloudflare},
		{[]string{"ns1.digitalocean.com"}, "digitalocean"},
		{[]string{"hydrogen.ns.hetzner.com", "oxygen.ns.hetzner.com"}, "hetzner"},
		{[]string{"ns-12.awsdns-01.com"}, "route53"},
		{[]string{"ns01.domaincontrol.com"}, "godaddy"},
		{[]string{"dns1.registrar-servers.com"}, "namecheap"},
		{[]string{"ns1.example.net"}, Other},
		{[]string{"fake.ns.cloudflare.com.evil.net"}, Other},
		{nil, ""},
	} {
		if got := FromNS(c.ns); got != c.want {
			t.Errorf("FromNS(%v) = %q, want %q", c.ns, got, c.want)
		}
	}
}

func TestDetectWalksUpToTheZone(t *testing.T) {
	old := LookupNS
	t.Cleanup(func() { LookupNS = old })
	LookupNS = func(_ context.Context, name string) ([]string, error) {
		switch name {
		case "example.com":
			return []string{"bob.ns.cloudflare.com", "ada.ns.cloudflare.com"}, nil
		case "gone.test":
			return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
		}
		return nil, errors.New("no NS")
	}
	r := Detect(context.Background(), "*.api.shop.example.com")
	if r.Domain != "example.com" || r.Host != Cloudflare || len(r.NS) != 2 || r.NS[0] != "ada.ns.cloudflare.com" || r.Err != "" {
		t.Errorf("Detect: %+v", r)
	}
	if r := Detect(context.Background(), "gone.test"); r.Host != "" || r.Err != "the domain does not exist in public DNS" {
		t.Errorf("a missing domain: %+v", r)
	}
	if !Known("hetzner") || Known("nope") || Label(Cloudflare) != "Cloudflare" || Keys()[0] != Cloudflare {
		t.Error("Known, Label, Keys")
	}
}
