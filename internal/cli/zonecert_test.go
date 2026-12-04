package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// originFiles writes a certificate and key for names, standing in for an
// Origin CA certificate saved from Cloudflare's dashboard.
func originFiles(t *testing.T, names ...string) (string, string) {
	t.Helper()
	chain, key, err := certs.SelfSignedPair(names, 365, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c, k := filepath.Join(dir, "origin.pem"), filepath.Join(dir, "origin.key")
	if err := os.WriteFile(c, chain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(k, key, 0o600); err != nil {
		t.Fatal(err)
	}
	return c, k
}

func TestOriginImportBecomesTheZoneCertificate(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	cf, key := originFiles(t, "example.com", "*.example.com")

	out := run(t, e, buf, ExitOK, "route", "add", "a.example.com", "--to", "container:web-1:3000", "--dns-host", "cloudflare", "--dns", "proxied",
		"--issue", "origin", "--cert-file", cf, "--key-file", key, "--yes")
	st, _ := model.Load(e.paths)
	d := st.Domain("example.com")
	if d == nil || d.DNS != "cloudflare" || d.Certs.Origin != "example.com-zone-origin" {
		t.Fatalf("the domain is recorded on Cloudflare with its zone certificate: %+v\n%s", d, out)
	}
	if r := st.Route("a.example.com"); r == nil || r.TLS == nil || r.TLS.Name != "example.com-zone-origin" || r.DNS != model.DNSProxied {
		t.Fatalf("a.example.com: %+v", r)
	}
	if !strings.Contains(out, "NgiTool does not change DNS") {
		t.Errorf("the record to make is named:\n%s", out)
	}

	// The next host of the zone reuses it: no flags, the domain's record says Cloudflare.
	out = run(t, e, buf, ExitOK, "route", "add", "b.example.com", "--to", "container:web-2:3000", "--yes")
	if !strings.Contains(out, "example.com-zone-origin") {
		t.Errorf("one line names the reused certificate:\n%s", out)
	}
	st, _ = model.Load(e.paths)
	if r := st.Route("b.example.com"); r == nil || r.TLS == nil || r.TLS.Name != "example.com-zone-origin" {
		t.Fatalf("b.example.com: %+v", r)
	}
	if len(st.Certs) != 1 {
		t.Errorf("still one certificate: %+v", st.Certs)
	}

	// Two levels down the wildcard does not cover it: off a terminal, HTTP only.
	run(t, e, buf, ExitOK, "route", "add", "x.y.example.com", "--to", "container:web-1:3000", "--yes")
	st, _ = model.Load(e.paths)
	if r := st.Route("x.y.example.com"); r == nil || r.TLS != nil {
		t.Errorf("x.y.example.com is not covered: %+v", r)
	}

	// Another DNS host: recorded, no Origin CA, proxied refused.
	out = run(t, e, buf, ExitOK, "route", "add", "shop.example.org", "--to", "container:web-2:3000", "--dns-host", "hetzner", "--yes")
	if !strings.Contains(out, "in Hetzner") {
		t.Errorf("the reminder names the DNS host:\n%s", out)
	}
	st, _ = model.Load(e.paths)
	if d := st.Domain("example.org"); d == nil || d.DNS != "hetzner" {
		t.Errorf("example.org recorded on Hetzner: %+v", d)
	}
	run(t, e, buf, ExitUsage, "route", "add", "api.example.org", "--to", "container:web-1:3000", "--dns", "proxied", "--yes")
	run(t, e, buf, ExitUsage, "route", "add", "api.example.org", "--to", "container:web-1:3000", "--dns-host", "nope", "--yes")
	run(t, e, buf, ExitUsage, "route", "add", "api.example.org", "--to", "container:web-1:3000", "--issue", "origin", "--yes")
}

func TestDomainAddDetectsTheDNSHost(t *testing.T) {
	e, buf := sandbox(t)
	fakeNS(t, map[string][]string{"example.com": {"ada.ns.cloudflare.com", "bob.ns.cloudflare.com"}, "example.net": {"ns1.digitalocean.com"}, "example.org": {"hydrogen.ns.hetzner.com"}})
	run(t, e, buf, ExitOK, "domain", "add", "example.com")
	run(t, e, buf, ExitOK, "dns", "add", "example.net")
	run(t, e, buf, ExitOK, "domain", "add", "example.org", "--dns-host", "hetzner")
	run(t, e, buf, ExitUsage, "domain", "add", "example.io", "--issue", "public")
	st, _ := model.Load(e.paths)
	for name, want := range map[string]string{"example.com": "cloudflare", "example.net": "digitalocean", "example.org": "hetzner"} {
		if d := st.Domain(name); d == nil || d.DNS != want {
			t.Errorf("%s: %+v, want %s", name, d, want)
		}
	}
	run(t, e, buf, ExitOK, "domain", "edit", "example.org", "--dns-host", "cloudflare")
	out := run(t, e, buf, ExitOK, "--no-color", "domain", "ls")
	for _, want := range []string{"example.com", "ada.ns.cloudflare.com", "DigitalOcean", "NS now say"} {
		if !strings.Contains(out, want) {
			t.Errorf("domain ls lacks %q:\n%s", want, out)
		}
	}
	out = run(t, e, buf, ExitOK, "domain", "ls", "--json")
	var rows []domainRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 3 || rows[0].Detected.Host != "cloudflare" {
		t.Fatalf("domain ls --json: %v\n%s", err, out)
	}
}

func TestConsolidateDryRunChangesNothing(t *testing.T) {
	e, buf := sandbox(t)
	fixture, err := os.ReadFile("../model/testdata/state-schema4.json")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(e.paths.Lib, 0o700)
	if err := os.WriteFile(e.paths.State, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(e.paths.State)
	out := run(t, e, buf, ExitOK, "--no-color", "cert", "consolidate", "--dry-run")
	if after, _ := os.ReadFile(e.paths.State); string(after) != string(before) {
		t.Fatalf("--dry-run changed state.json")
	}
	for _, want := range []string{"app.example.com: an Origin CA certificate is pasted on a terminal",
		"blog.example.org: a browser-trusted wildcard needs Let's Encrypt DNS-01", "dry run — nothing was changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	out = run(t, e, buf, ExitOK, "cert", "consolidate", "--dry-run", "--json")
	var p consolidatePlan
	if err := json.Unmarshal([]byte(out), &p); err != nil || len(p.Groups) != 0 || len(p.Kept) != 4 {
		t.Fatalf("plan JSON: %v\n%s", err, out)
	}
}

func TestConsolidateMovesRoutesAndRemovesOldCerts(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	for _, h := range []string{"a.example.com", "b.example.com"} {
		cf, key := originFiles(t, h)
		run(t, e, buf, ExitOK, "route", "add", h, "--to", "container:web-1:3000", "--dns-host", "cloudflare", "--dns", "proxied",
			"--issue", "origin", "--cert-file", cf, "--key-file", key, "--yes")
	}
	st, _ := model.Load(e.paths)
	if len(st.Certs) != 2 {
		t.Fatalf("two per-host certificates first: %+v", st.Certs)
	}
	old := st.Cert("ctr:front", "a.example.com").HostCert

	cf, key := originFiles(t, "example.com", "*.example.com")
	run(t, e, buf, ExitOK, "domain", "add", "example.com", "--issue", "origin", "--cert-file", cf, "--key-file", key, "--instance", "ctr:front", "--yes")
	out := run(t, e, buf, ExitOK, "cert", "consolidate", "--remove-old", "--yes")
	st, _ = model.Load(e.paths)
	for _, id := range []string{"a.example.com", "b.example.com"} {
		if r := st.Route(id); r.TLS == nil || r.TLS.Name != "example.com-zone-origin" {
			t.Errorf("%s: %+v\n%s", id, r.TLS, out)
		}
	}
	if len(st.Certs) != 1 || st.Domain("example.com").Certs.Origin != "example.com-zone-origin" {
		t.Errorf("only the zone certificate is left: %+v", st.Certs)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("--remove-old deletes the old files: %v", err)
	}
	out = run(t, e, buf, ExitOK, "--no-color", "cert", "consolidate", "--dry-run")
	if !strings.Contains(out, "nothing to move") {
		t.Errorf("a second run has nothing to do:\n%s", out)
	}
}
