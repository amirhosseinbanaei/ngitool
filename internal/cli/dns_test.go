package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

func TestDNSAccountsAddListEditRemove(t *testing.T) {
	e, buf := sandbox(t)
	newFakeCF(t, map[string][]string{"cf-tok-a": {"example.com"}, "cf-tok-b": {"example.net", "example.com"}})
	do := newFakeDO(t, "do-tok", "example.org")

	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf-a", "--token-file", tokenFileFor(t, "cf-tok-a"))
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf-b", "--label", "client", "--token-file", tokenFileFor(t, "cf-tok-b"))
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "digitalocean", "--name", "do", "--token-file", tokenFileFor(t, "do-tok"))
	out := run(t, e, buf, ExitFail, "dns", "account", "add", "--kind", "digitalocean", "--name", "do-bad", "--token-file", tokenFileFor(t, "nope"))
	if !strings.Contains(out, "Unable to authenticate") {
		t.Errorf("a token the provider refuses is not kept:\n%s", out)
	}
	run(t, e, buf, ExitUsage, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf-c")

	// The secret is a 0600 file in a 0700 dir; state.json never holds it.
	sec := filepath.Join(e.paths.Etc, "dns", "cf-a.json")
	if fi, err := os.Stat(sec); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file: %v", err)
	}
	if di, _ := os.Stat(filepath.Dir(sec)); di.Mode().Perm() != 0o700 {
		t.Error("secret dir mode")
	}
	b, _ := os.ReadFile(e.paths.State)
	if strings.Contains(string(b), "cf-tok-a") || strings.Contains(string(b), "do-tok") {
		t.Fatal("a token reached state.json")
	}

	out = run(t, e, buf, ExitOK, "dns", "account", "ls", "--json")
	var rows []acctRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 3 || rows[1].Label != "client" || !rows[0].DefaultProxied || rows[2].Caps.Proxy {
		t.Fatalf("ls --json: %v\n%s", err, out)
	}
	if strings.Contains(out, "cf-tok") {
		t.Fatal("ls --json printed a token")
	}

	// Two accounts see example.com: off a terminal --account is needed (CERT-09).
	out = run(t, e, buf, ExitUsage, "domain", "add", "example.com")
	if !strings.Contains(out, "cf-a, cf-b") || !strings.Contains(out, "--account") {
		t.Errorf("ambiguous zone names the accounts and --account:\n%s", out)
	}
	run(t, e, buf, ExitOK, "domain", "add", "example.com", "--account", "cf-a", "--issue", "none")
	run(t, e, buf, ExitOK, "domain", "add", "example.org", "--issue", "none")
	st, _ := model.Load(e.paths)
	if d := st.Domain("example.com"); d == nil || d.Account != "cf-a" || d.Zone == nil || d.Zone.ID != "id-example-com" {
		t.Fatalf("domain example.com: %+v", d)
	}
	if d := st.Domain("example.org"); d == nil || d.Account != "do" {
		t.Fatalf("the only account seeing example.org owns it: %+v", d)
	}

	run(t, e, buf, ExitOK, "dns", "account", "edit", "cf-a", "--rename", "cf-main", "--label", "main")
	st, _ = model.Load(e.paths)
	if st.DNSAccount("cf-main") == nil || st.Domain("example.com").Account != "cf-main" || st.DNSAccount("cf-main").Secret != filepath.Join(e.paths.Etc, "dns", "cf-main.json") {
		t.Fatalf("rename moves the domain and the secret: %+v", st.DNSAccounts)
	}
	if _, err := os.Stat(filepath.Join(e.paths.Etc, "dns", "cf-main.json")); err != nil {
		t.Error("renamed secret file:", err)
	}

	out = run(t, e, buf, ExitFail, "dns", "account", "rm", "cf-main", "--yes")
	if !strings.Contains(out, "owns example.com") {
		t.Errorf("rm is refused while a domain uses it:\n%s", out)
	}
	run(t, e, buf, ExitOK, "dns", "account", "rm", "cf-b", "--yes")
	if _, err := os.Stat(filepath.Join(e.paths.Etc, "dns", "cf-b.json")); !os.IsNotExist(err) {
		t.Error("rm deletes the secret file")
	}

	out = run(t, e, buf, ExitOK, "dns", "account", "verify", "--json")
	var vs []verifyRow
	if err := json.Unmarshal([]byte(out), &vs); err != nil || len(vs) != 2 || !vs[0].OK {
		t.Fatalf("verify: %v %s", err, out)
	}
	out = run(t, e, buf, ExitOK, "dns", "zones", "--json")
	if !strings.Contains(out, `"zone":"example.org"`) && !strings.Contains(out, `"zone": "example.org"`) {
		t.Errorf("zones: %s", out)
	}
	_ = do
}

func TestAcmeHookSetsAndDeletesTheTXT(t *testing.T) {
	e, buf := sandbox(t)
	do := newFakeDO(t, "do-tok", "example.org")
	dir := filepath.Join(t.TempDir(), "secrets", "dns")
	_, err := writeStackCopy(filepath.Dir(filepath.Dir(dir)), model.DNSAccount{Name: "do", Kind: "digitalocean"}, "do-tok")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CERTBOT_DOMAIN", "example.org")
	t.Setenv("CERTBOT_VALIDATION", "token-value-1")
	run(t, e, buf, ExitOK, "dns", "acme-hook", "auth", "--account", "do", "--secrets-dir", dir, "--wait", "0")
	if got := do.txt(); len(got) != 1 || got[0] != "_acme-challenge=token-value-1" {
		t.Fatalf("auth sets the TXT: %v\n%s", got, buf)
	}
	run(t, e, buf, ExitOK, "dns", "acme-hook", "cleanup", "--account", "do", "--secrets-dir", dir)
	if got := do.txt(); len(got) != 0 {
		t.Fatalf("cleanup deletes it: %v", got)
	}
	run(t, e, buf, ExitUsage, "dns", "acme-hook", "auth", "--account", "../etc", "--secrets-dir", dir)
	if strings.Contains(buf.String(), "do-tok") {
		t.Fatal("the hook printed the token")
	}
}

// A zone ID belongs to one provider: moving a domain to another account
// drops the old one, and a cached zone without an ID is looked up again.
func TestDomainMoveDropsTheOtherProvidersZoneID(t *testing.T) {
	e, buf := sandbox(t)
	newFakeCF(t, map[string][]string{"cf-tok-a": {"example.com"}})
	newFakeDO(t, "do-tok", "example.org")
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf-a", "--token-file", tokenFileFor(t, "cf-tok-a"))
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "digitalocean", "--name", "do", "--token-file", tokenFileFor(t, "do-tok"))
	run(t, e, buf, ExitOK, "domain", "add", "example.com", "--account", "cf-a", "--issue", "none")
	run(t, e, buf, ExitOK, "domain", "edit", "example.com", "--account", "do", "--force")
	st, _ := model.Load(e.paths)
	d := st.Domain("example.com")
	if d == nil || d.Account != "do" || d.Zone == nil || d.Zone.ID != "" || d.Zone.Name != "example.com" {
		t.Fatalf("the Cloudflare zone ID is not kept for DigitalOcean: %+v %+v", d, d.Zone)
	}
	api := &dnsAcct{DNSAccount: model.DNSAccount{Name: "do", Kind: "digitalocean"}}
	manual := &dnsAcct{DNSAccount: model.DNSAccount{Name: "registrar", Kind: "manual"}}
	if cachedZoneOK(d.Zone, api) || !cachedZoneOK(d.Zone, manual) || cachedZoneOK(nil, manual) {
		t.Error("a zone without an ID is only trusted for an account without an API")
	}
}
