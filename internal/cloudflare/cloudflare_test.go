package cloudflare

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSync(t *testing.T) {
	pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ips-v4":
			_, _ = io.WriteString(w, strings.Repeat("198.51.100.0/24\n", 8))
		case "/ips-v6":
			_, _ = io.WriteString(w, "2001:db8::/32\n2001:db8:1::/48\n")
		case "/aop.pem":
			_, _ = io.WriteString(w, "-----BEGIN CERTIFICATE-----\nAOP\n-----END CERTIFICATE-----\n")
		case "/cdn-cgi/trace":
			_, _ = io.WriteString(w, "fl=1\nip=203.0.113.10\nts=1\n")
		}
	}))
	defer pub.Close()
	old := [4]string{IPsV4URL, IPsV6URL, AOPCAURL, TraceURL}
	defer func() { IPsV4URL, IPsV6URL, AOPCAURL, TraceURL = old[0], old[1], old[2], old[3] }()
	IPsV4URL, IPsV6URL, AOPCAURL, TraceURL = pub.URL+"/ips-v4", pub.URL+"/ips-v6", pub.URL+"/aop.pem", pub.URL+"/cdn-cgi/trace"
	s, err := FetchSync(context.Background(), nil)
	if err != nil || len(s.Ranges) != 10 || !strings.Contains(s.AOPCA, "AOP") {
		t.Fatalf("sync: %+v %v", s, err)
	}
	conf := RealIPConf(s.Ranges, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if !strings.Contains(conf, "on 2026-01-02") || !strings.Contains(conf, "set_real_ip_from 2001:db8::/32;") || !strings.HasSuffix(conf, "real_ip_header CF-Connecting-IP;\n") {
		t.Errorf("realip:\n%s", conf)
	}
	if ip := PublicIP(context.Background(), nil); ip != "203.0.113.10" {
		t.Errorf("public ip: %q", ip)
	}
	IPsV6URL = pub.URL + "/nothing"
	if _, err := FetchSync(context.Background(), nil); err == nil {
		t.Error("too few ranges must fail")
	}
}

func TestSyncRefusesAnythingButARealRange(t *testing.T) {
	for _, ok := range []string{"173.245.48.0/20", "2400:cb00::/32"} {
		if _, err := checkRange(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0/0", "::/0", "1.2.3.4", "1.2.3.0/24;include", "a/b", "10.0.0.0/33"} {
		if _, err := checkRange(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("198.51.100.0/24\n", 8)+"0.0.0.0/0\n")
	}))
	defer pub.Close()
	old := [2]string{IPsV4URL, IPsV6URL}
	defer func() { IPsV4URL, IPsV6URL = old[0], old[1] }()
	IPsV4URL, IPsV6URL = pub.URL+"/v4", pub.URL+"/v6"
	if _, err := FetchSync(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "every address") {
		t.Errorf("a /0 in the answer must fail the sync: %v", err)
	}
}
