package model

import (
	"strings"
	"testing"
)

// Values that would end an nginx directive and write config of their own
// are refused where they are parsed (RP-26).
func TestInjectionIsRefusedAtParse(t *testing.T) {
	if _, err := NormalizeHost("~^a;return 200 pwned"); err == nil || !strings.Contains(err.Error(), "RP-26") {
		t.Errorf("regex host with ; and a space: %v", err)
	}
	if _, err := NormalizeHost(`~^(www\.)?shop\.example\.com$`); err != nil {
		t.Errorf("a normal regex host is fine: %v", err)
	}
	for _, spec := range []string{
		"addr:evil;return:80",
		"container:web;proxy_pass:3000",
		"service:shop/web{:3000",
		"app:shop/we b:3000",
		"unix:/run/a.sock;include",
		"static:site#x",
		"evil}.example.com:80",
	} {
		if _, _, err := ParseMember(spec); err == nil {
			t.Errorf("%s: accepted", spec)
		}
	}
	for _, spec := range []string{"container:shop-web-1:3000", "service:shop/web:3000", "app:shop/web:3000",
		"10.0.0.5:8080", "[2001:db8::1]:8080", "https://api.example.com", "unix:/run/app.sock", "static:site"} {
		if _, _, err := ParseMember(spec); err != nil {
			t.Errorf("%s: %v", spec, err)
		}
	}
}

// The same rules run on state that reached state.json another way.
func TestInjectionIsRefusedByChecks(t *testing.T) {
	rep := scan()
	st := &State{}
	p := Pool{Name: "p", Instance: "ctr:front", Method: Hash, HashKey: "$request_uri\n    server 6.6.6.6:80", Scheme: "http",
		ErrorPage: "https://x/; return 200 pwned",
		Members:   []Member{{Kind: KindAddress, Ref: "a;b", Port: 80}}}
	st.Pools = []Pool{p}
	ps := CheckPool(st, rep, &st.Pools[0])
	n := 0
	for _, pr := range ps {
		if pr.Code == "RP-26" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("hash key, error page and member each give RP-26, got %d: %s", n, codes(ps))
	}
	st.Pools[0].HashKey, st.Pools[0].ErrorPage = "$cookie_session$arg_v", "/maintenance.html"
	st.Pools[0].Members = []Member{{Kind: KindAddress, Ref: "10.0.0.5", Port: 80}}
	if ps := CheckPool(st, rep, &st.Pools[0]); has(ps, "RP-26", true) {
		t.Errorf("clean pool: %s", codes(ps))
	}
	r := Route{ID: "~^a b", Instance: "ctr:front", Host: "~^a b", Pool: "p", HTTP: HTTPRedirect,
		Options: Options{UpstreamTLS: &UpstreamTLS{ServerName: "x;y", CA: "/etc/ca.pem"}}}
	st.Routes = []Route{r}
	ps = CheckRoute(st, rep, &st.Routes[0])
	n = 0
	for _, pr := range ps {
		if pr.Code == "RP-26" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("regex host and SNI name give RP-26, got %d: %s", n, codes(ps))
	}
}
