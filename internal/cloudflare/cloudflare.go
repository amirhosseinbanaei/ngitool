// Package cloudflare is what NgiTool reads from Cloudflare's public
// endpoints, with no account and no token: this server's public IP, and
// the real-IP ranges plus the Authenticated Origin Pulls CA for the edge
// stack (cf-sync). NgiTool never calls Cloudflare's API.
package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Endpoints. Tests point them at an httptest server.
var (
	TraceURL = "https://1.1.1.1/cdn-cgi/trace"
	IPsV4URL = "https://www.cloudflare.com/ips-v4"
	IPsV6URL = "https://www.cloudflare.com/ips-v6"
	AOPCAURL = "https://developers.cloudflare.com/ssl/static/authenticated_origin_pull_ca.pem"
)

// Error is a public endpoint that could not be read, or answered
// something unexpected.
type Error struct{ Msg string }

func (e *Error) Error() string { return "Cloudflare: " + e.Msg }

func reason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "timeout"
		}
		return ue.Err.Error()
	}
	return err.Error()
}

var ipRE = regexp.MustCompile(`(?m)^ip=([0-9.]+)$`)

// PublicIP is this server's public IPv4 as Cloudflare sees it, "" when
// unknown.
func PublicIP(ctx context.Context, client *http.Client) string {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	body, err := get(ctx, client, TraceURL)
	if err != nil {
		return ""
	}
	if m := ipRE.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

func get(ctx context.Context, client *http.Client, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", &Error{Msg: u + ": " + reason(err)}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return "", &Error{Msg: fmt.Sprintf("%s: HTTP %d", u, res.StatusCode)}
	}
	return string(b), nil
}

// Sync is what cf-sync fetches: the ranges real_ip trusts, and the AOP CA
// ("" when it could not be fetched; it is needed only for AOP).
type Sync struct {
	Ranges []string
	AOPCA  string
}

// FetchSync downloads Cloudflare's IPv4 and IPv6 ranges and the AOP CA.
func FetchSync(ctx context.Context, client *http.Client) (Sync, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	var s Sync
	for _, u := range []string{IPsV4URL, IPsV6URL} {
		body, err := get(ctx, client, u)
		if err != nil {
			return s, err
		}
		for _, f := range strings.Fields(body) {
			r, err := checkRange(f)
			if err != nil {
				return Sync{}, err
			}
			s.Ranges = append(s.Ranges, r)
		}
	}
	if len(s.Ranges) < 10 {
		return s, &Error{Msg: "unexpected answer from cloudflare.com/ips"}
	}
	if ca, err := get(ctx, client, AOPCAURL); err == nil && strings.Contains(ca, "BEGIN CERTIFICATE") {
		s.AOPCA = ca
	}
	return s, nil
}

// checkRange accepts one entry of cloudflare.com/ips-v4|v6 only when it is
// a CIDR that is not /0 (which would trust every client's
// CF-Connecting-IP), and returns it in canonical form — so nothing but an
// address range ever reaches set_real_ip_from.
func checkRange(f string) (string, error) {
	_, n, err := net.ParseCIDR(f)
	if err != nil {
		return "", &Error{Msg: "unexpected answer from cloudflare.com/ips: " + strconv.Quote(f) + " is not an IP range"}
	}
	if ones, _ := n.Mask.Size(); ones == 0 {
		return "", &Error{Msg: "unexpected answer from cloudflare.com/ips: " + f + " would trust every address"}
	}
	return n.String(), nil
}

// RealIPConf is conf.d/cloudflare-realip.conf for ranges.
func RealIPConf(ranges []string, day time.Time) string {
	var b strings.Builder
	b.WriteString("# Written by ngitool edge cf-sync on " + day.UTC().Format("2006-01-02") + " — do not edit by hand.\n")
	b.WriteString("# Restores the real visitor IP from Cloudflare's CF-Connecting-IP header.\n")
	for _, r := range ranges {
		b.WriteString("set_real_ip_from " + r + ";\n")
	}
	b.WriteString("real_ip_header CF-Connecting-IP;\n")
	return b.String()
}
