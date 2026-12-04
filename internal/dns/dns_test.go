package dns

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

func TestRegistryHasTheFourKinds(t *testing.T) {
	var names []string
	for _, k := range Kinds() {
		names = append(names, k.Name)
		p := k.New(Secret{Token: "x"})
		if p.Kind() != k.Name || p.Caps() != k.Caps {
			t.Errorf("%s: Kind/Caps of the driver differ from the registry", k.Name)
		}
	}
	if strings.Join(names, ",") != "cloudflare,digitalocean,hetzner,manual" {
		t.Fatalf("kinds: %v", names)
	}
	if _, err := KindOf("route53"); err == nil || !strings.Contains(err.Error(), "cloudflare, digitalocean") {
		t.Errorf("unknown kind must name the known ones: %v", err)
	}
}

func TestNames(t *testing.T) {
	if got := strings.Join(Suffixes("a.b.example.com"), " "); got != "a.b.example.com b.example.com example.com" {
		t.Error(got)
	}
	if Relative("example.com", "example.com") != "@" || Relative("_acme-challenge.www.example.com", "example.com") != "_acme-challenge.www" {
		t.Error("Relative")
	}
	if Absolute("@", "example.com") != "example.com" || Absolute("www", "example.com") != "www.example.com" {
		t.Error("Absolute")
	}
	if ChallengeName("*.example.com") != "_acme-challenge.example.com" {
		t.Error("ChallengeName")
	}
}

func TestDigitalOceanDriver(t *testing.T) {
	f, srv := newFakeDO(t, "do-token", "example.com")
	t.Setenv("NGITOOL_DNS_DIGITALOCEAN_URL", srv.URL)
	ctx := context.Background()
	p, _ := New("digitalocean", Secret{Token: "do-token"})
	if err := p.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	bad, _ := New("digitalocean", Secret{Token: "wrong"})
	if err := bad.Verify(ctx); err == nil || !strings.Contains(err.Error(), "Unable to authenticate") {
		t.Errorf("a bad token names DigitalOcean's reason: %v", err)
	}
	z, err := p.FindZone(ctx, "a.b.example.com")
	if err != nil || z == nil || z.Name != "example.com" {
		t.Fatalf("FindZone: %v %v", z, err)
	}
	if z, _ := p.FindZone(ctx, "app.example.org"); z != nil {
		t.Error("a zone the account lacks is nil")
	}
	if res, err := p.UpsertA(ctx, *z, "app.example.com", "203.0.113.10", false); err != nil || res != Created {
		t.Fatal(res, err)
	}
	if res, _ := p.UpsertA(ctx, *z, "app.example.com", "203.0.113.10", false); res != Unchanged {
		t.Error("same IP is unchanged:", res)
	}
	if res, _ := p.UpsertA(ctx, *z, "app.example.com", "203.0.113.11", false); res != Updated {
		t.Error("new IP updates:", res)
	}
	if f.records["example.com"][0].Name != "app" || f.records["example.com"][0].Data != "203.0.113.11" {
		t.Errorf("record: %+v", f.records["example.com"])
	}
	f.records["example.com"] = append(f.records["example.com"], doRecord{ID: 8, Type: "A", Name: "app", Data: "198.51.100.7"})
	if res, err := p.UpsertA(ctx, *z, "app.example.com", "203.0.113.11", false); err != nil || res != Updated {
		t.Error("a stale second A record is an update:", res, err)
	}
	if n := countDO(f, "A"); n != 1 {
		t.Errorf("the stale A record is deleted: %d left", n)
	}
	f.records["example.com"] = append(f.records["example.com"], doRecord{ID: 7, Type: "CNAME", Name: "shop", Data: "elsewhere.example.net."})
	if _, err := p.UpsertA(ctx, *z, "shop.example.com", "203.0.113.10", false); err == nil || !strings.Contains(err.Error(), "CNAME") {
		t.Error("a CNAME is never replaced:", err)
	}
	// DNS-01: two values side by side, removed one at a time.
	for _, v := range []string{"v1", "v2", "v1"} {
		if err := p.SetTXT(ctx, *z, "_acme-challenge.example.com", v); err != nil {
			t.Fatal(err)
		}
	}
	if n := countDO(f, "TXT"); n != 2 {
		t.Errorf("TXT values: %d, want 2", n)
	}
	_ = p.DeleteTXT(ctx, *z, "_acme-challenge.example.com", "v1")
	if n := countDO(f, "TXT"); n != 1 {
		t.Errorf("after delete: %d", n)
	}
	if n, err := p.DeleteRecords(ctx, *z, "app.example.com"); err != nil || n != 1 {
		t.Error(n, err)
	}
	zs, _ := p.Zones(ctx)
	if len(zs) != 1 || zs[0].Name != "example.com" {
		t.Errorf("Zones: %v", zs)
	}
}

func countDO(f *fakeDO, typ string) int {
	n := 0
	for _, r := range f.records["example.com"] {
		if r.Type == typ {
			n++
		}
	}
	return n
}

func TestHetznerDriver(t *testing.T) {
	f, srv := newFakeHZ(t, "hz-token", "example.com")
	t.Setenv("NGITOOL_DNS_HETZNER_URL", srv.URL)
	ctx := context.Background()
	p, _ := New("hetzner", Secret{Token: "hz-token"})
	if err := p.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	old, _ := New("hetzner", Secret{Token: "dns-console-token"})
	if err := old.Verify(ctx); err == nil || !strings.Contains(err.Error(), "old DNS Console") {
		t.Errorf("a rejected token gets the DNS Console hint: %v", err)
	}
	z, err := p.FindZone(ctx, "api.example.com")
	if err != nil || z == nil || z.ID != "1000" {
		t.Fatalf("FindZone: %+v %v", z, err)
	}
	if res, err := p.UpsertA(ctx, *z, "example.com", "203.0.113.10", false); err != nil || res != Created {
		t.Fatal(res, err)
	}
	if rs := f.rrsets[1000]["@/A"]; len(rs.Records) != 1 || rs.Records[0].Value != "203.0.113.10" {
		t.Errorf("the apex is @: %+v", f.rrsets[1000])
	}
	if res, _ := p.UpsertA(ctx, *z, "example.com", "203.0.113.12", false); res != Updated || f.rrsets[1000]["@/A"].Records[0].Value != "203.0.113.12" {
		t.Error("set_records replaces the value:", res)
	}
	f.rrsets[1000]["www/CNAME"] = hzRRSet{Name: "www", Type: "CNAME", Records: []hzValue{{Value: "example.com."}}}
	if _, err := p.UpsertA(ctx, *z, "www.example.com", "203.0.113.10", false); err == nil || !strings.Contains(err.Error(), "CNAME") {
		t.Error("CNAME refused:", err)
	}
	_ = p.SetTXT(ctx, *z, "_acme-challenge.example.com", "abc")
	_ = p.SetTXT(ctx, *z, "_acme-challenge.example.com", "def")
	rs := f.rrsets[1000]["_acme-challenge/TXT"]
	if len(rs.Records) != 2 || rs.Records[0].Value != `"abc"` {
		t.Fatalf("TXT values are quoted and added: %+v", rs)
	}
	_ = p.DeleteTXT(ctx, *z, "_acme-challenge.example.com", "abc")
	if rs := f.rrsets[1000]["_acme-challenge/TXT"]; len(rs.Records) != 1 || rs.Records[0].Value != `"def"` {
		t.Errorf("remove_records takes one value: %+v", rs)
	}
	_ = p.DeleteTXT(ctx, *z, "_acme-challenge.example.com", "def")
	if _, ok := f.rrsets[1000]["_acme-challenge/TXT"]; ok {
		t.Error("the last value deletes the rrset")
	}
	if n, err := p.DeleteRecords(ctx, *z, "example.com"); err != nil || n != 1 {
		t.Error(n, err)
	}
}

func TestCloudflareDriverThroughTheOverride(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/zones" && r.URL.Query().Get("name") == "example.com":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.com"}]}`))
		case r.URL.Path == "/zones" && r.URL.Query().Get("name") == "":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.com"}]}`))
		case r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		case r.URL.Path == "/certificates":
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
		default:
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		}
	}))
	defer srv.Close()
	t.Setenv("NGITOOL_DNS_CLOUDFLARE_URL", srv.URL)
	p, _ := New("cloudflare", Secret{Token: "t"})
	z, err := p.FindZone(context.Background(), "a.example.com")
	if err != nil || z == nil || z.ID != "z1" {
		t.Fatal(z, err)
	}
	miss := p.(ScopeChecker).MissingScopes(context.Background())
	if len(miss) != 1 || !strings.Contains(miss[0], "SSL and Certificates") {
		t.Errorf("a token without SSL and Certificates is named: %v", miss)
	}
}

func TestManualIsByHand(t *testing.T) {
	p, _ := New("manual", Secret{})
	z := model.Zone{Name: "example.org"}
	_, err := p.UpsertA(context.Background(), z, "app.example.org", "203.0.113.10", false)
	b, ok := AsByHand(err)
	if !ok || len(b.Records) != 1 || b.Records[0].Type != "A" || b.Records[0].Value != "203.0.113.10" {
		t.Fatalf("manual returns the record to create: %v", err)
	}
	if err := p.SetTXT(context.Background(), z, "_acme-challenge.example.org", "v"); !strings.Contains(err.Error(), `create TXT _acme-challenge.example.org "v"`) {
		t.Error(err)
	}
	if p.Caps() != (Caps{}) {
		t.Error("manual can do nothing automatically")
	}
}

func TestSecretFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dns")
	p := filepath.Join(dir, "acct.json")
	if err := WriteSecret(p, Secret{Kind: "hetzner", Token: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	di, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("modes %v %v", fi.Mode(), di.Mode())
	}
	s, err := ReadSecret(p)
	if err != nil || s.Token != "s3cret" || s.Kind != "hetzner" {
		t.Fatal(s, err)
	}
	ini := filepath.Join(dir, "cloudflare.ini")
	_ = WriteCloudflareINI(ini, "cf-tok")
	if s, err := ReadSecret(ini); err != nil || s.Token != "cf-tok" || s.Kind != "cloudflare" {
		t.Error(s, err)
	}
	_ = os.WriteFile(ini, []byte("dns_cloudflare_api_token = PASTE_TOKEN_HERE\n"), 0o600)
	if _, err := ReadSecret(ini); err == nil {
		t.Error("the placeholder is no token")
	}
	link := filepath.Join(dir, "link.json")
	_ = os.Symlink(p, link)
	if _, err := ReadSecret(link); err == nil {
		t.Error("a symlinked secret is refused")
	}
}

func TestWaiterPollsEveryNameServer(t *testing.T) {
	seen := map[string]int{}
	w := Waiter{Timeout: time.Minute, Interval: time.Second, Sleep: func(time.Duration) {},
		NS: func(context.Context, string) ([]string, error) { return []string{"ns1:53", "ns2:53"}, nil },
		LookupTXT: func(_ context.Context, server, _ string) ([]string, error) {
			seen[server]++
			if server == "ns2:53" && seen[server] < 3 {
				return nil, errors.New("NXDOMAIN")
			}
			return []string{`"tok"`}, nil
		}}
	if err := w.Wait(context.Background(), "example.com", "_acme-challenge.example.com", "tok"); err != nil {
		t.Fatal(err)
	}
	if seen["ns2:53"] != 3 {
		t.Errorf("polled ns2 %d times", seen["ns2:53"])
	}
	w.Timeout = time.Nanosecond
	w.LookupTXT = func(context.Context, string, string) ([]string, error) { return nil, nil }
	if err := w.Wait(context.Background(), "example.com", "x", "tok"); err == nil || !strings.Contains(err.Error(), "ns1, ns2") {
		t.Errorf("the timeout names the servers: %v", err)
	}
}

func TestHetznerWaitsForActionsAndRetriesLocked(t *testing.T) {
	f, srv := newFakeHZ(t, "hz-token", "example.com")
	t.Setenv("NGITOOL_DNS_HETZNER_URL", srv.URL)
	slept := 0
	old := hzSleep
	hzSleep = func(context.Context, time.Duration) error { slept++; return nil }
	t.Cleanup(func() { hzSleep = old })
	ctx := context.Background()
	p, _ := New("hetzner", Secret{Token: "hz-token"})
	z := model.Zone{ID: "1000", Name: "example.com"}
	f.locked = 2
	if err := p.SetTXT(ctx, z, "_acme-challenge.example.com", "v1"); err != nil {
		t.Fatal(err)
	}
	if f.polls == 0 {
		t.Error("a running action is polled until it is done")
	}
	if slept < 3 {
		t.Errorf("two locked answers are retried, then the action is polled: slept %d", slept)
	}
	if rs := f.rrsets[1000]["_acme-challenge/TXT"]; len(rs.Records) != 1 {
		t.Errorf("the TXT record was written after the zone unlocked: %+v", rs)
	}
}
