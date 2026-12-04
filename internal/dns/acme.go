package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Lookup answers TXT queries for name from one name server.
type Lookup func(ctx context.Context, server, name string) ([]string, error)

// Waiter waits until a TXT value is visible on every authoritative name
// server of a zone — instead of a fixed sleep, so DNS-01 asks Let's
// Encrypt as soon as (and not before) the record can be seen.
type Waiter struct {
	Timeout  time.Duration
	Interval time.Duration
	// NS returns the zone's name servers as host:port; LookupTXT asks one.
	// nil uses the system resolver for NS and a Go resolver dialling the
	// server for TXT.
	NS        func(ctx context.Context, zone string) ([]string, error)
	LookupTXT Lookup
	Sleep     func(time.Duration) // tests
}

// AuthoritativeNS are the zone's NS hosts with port 53.
func AuthoritativeNS(ctx context.Context, zone string) ([]string, error) {
	nss, err := net.DefaultResolver.LookupNS(ctx, zone)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ns := range nss {
		out = append(out, net.JoinHostPort(strings.TrimSuffix(ns.Host, "."), "53"))
	}
	if len(out) == 0 {
		return nil, errors.New("no NS records for " + zone)
	}
	return out, nil
}

// LookupTXTAt asks server (host:port) directly, without a cache between.
func LookupTXTAt(ctx context.Context, server, name string) ([]string, error) {
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, server)
	}}
	return r.LookupTXT(ctx, name)
}

// Wait returns when value is a TXT of name on every name server of zone,
// or an error naming the servers that do not have it yet at the timeout.
func (w Waiter) Wait(ctx context.Context, zone, name, value string) error {
	if w.Timeout <= 0 {
		return nil
	}
	ns, lookup, sleep := w.NS, w.LookupTXT, w.Sleep
	if ns == nil {
		ns = AuthoritativeNS
	}
	if lookup == nil {
		lookup = LookupTXTAt
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	interval := w.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	servers, err := ns(ctx, zone)
	if err != nil {
		return fmt.Errorf("the name servers of %s: %w", zone, err)
	}
	deadline := time.Now().Add(w.Timeout)
	for {
		var missing []string
		for _, s := range servers {
			qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			vals, err := lookup(qctx, s, name)
			cancel()
			if err != nil || !hasValue(vals, value) {
				missing = append(missing, strings.TrimSuffix(s, ":53"))
			}
		}
		if len(missing) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is not visible yet on %s after %s", name, strings.Join(missing, ", "), w.Timeout)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		sleep(interval)
	}
}

func hasValue(vals []string, v string) bool {
	for _, x := range vals {
		if strings.Trim(x, `"`) == v {
			return true
		}
	}
	return false
}
