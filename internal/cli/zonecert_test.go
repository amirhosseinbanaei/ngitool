package cli

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/state"
)

func TestRoutesOfAZoneShareOneZoneCertificate(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	cf := newFakeCF(t, map[string][]string{"cf-tok": {"example.com"}})
	for _, h := range []string{"a.example.com", "b.example.com", "x.y.example.com"} {
		cf.records["cf-tok"] = append(cf.records["cf-tok"], map[string]any{"id": "r-" + h, "type": "A", "name": h, "content": "203.0.113.10", "proxied": true})
	}
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf", "--token-file", tokenFileFor(t, "cf-tok"))
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")

	out := run(t, e, buf, ExitOK, "route", "add", "a.example.com", "--to", "container:web-1:3000", "--yes")
	if cf.originCalls() != 1 || strings.Join(cf.origin[0], ",") != "example.com,*.example.com" {
		t.Fatalf("the first host issues the zone certificate: %v\n%s", cf.origin, out)
	}
	out = run(t, e, buf, ExitOK, "route", "add", "b.example.com", "--to", "container:web-2:3000", "--yes")
	if cf.originCalls() != 1 {
		t.Fatalf("the second host reuses it, no issuance: %v\n%s", cf.origin, out)
	}
	if !strings.Contains(out, "example.com-zone-origin") {
		t.Errorf("one line names the reused certificate:\n%s", out)
	}
	st, _ := model.Load(e.paths)
	d := st.Domain("example.com")
	if d == nil || d.Account != "cf" || d.Certs.Origin != "example.com-zone-origin" {
		t.Fatalf("the domain points at its zone certificate: %+v", d)
	}
	for _, id := range []string{"a.example.com", "b.example.com"} {
		if r := st.Route(id); r == nil || r.TLS == nil || r.TLS.Name != "example.com-zone-origin" {
			t.Fatalf("%s: %+v", id, r)
		}
	}

	// Two levels down: *.example.com does not cover it; the zone certificate
	// is reissued with *.y.example.com and every route follows.
	out = run(t, e, buf, ExitOK, "route", "add", "x.y.example.com", "--to", "container:web-1:3000", "--yes")
	if cf.originCalls() != 2 || strings.Join(cf.origin[1], ",") != "example.com,*.example.com,*.y.example.com" {
		t.Fatalf("one reissue with *.y.example.com: %v\n%s", cf.origin, out)
	}
	st, _ = model.Load(e.paths)
	if n := len(st.Certs); n != 1 {
		t.Errorf("still one certificate: %d", n)
	}
	for _, id := range []string{"a.example.com", "b.example.com", "x.y.example.com"} {
		r := st.Route(id)
		if r == nil || r.TLS == nil || r.TLS.Name != "example.com-zone-origin" || !model.Covers(r.TLS.Names, "x.y.example.com") {
			t.Errorf("%s re-pointed at the reissued certificate: %+v", id, r.TLS)
		}
	}

	// --issue still makes a dedicated certificate; --cert still wins.
	run(t, e, buf, ExitOK, "route", "add", "c.example.com", "--to", "container:web-2:3000", "--issue", "self-signed", "--yes")
	st, _ = model.Load(e.paths)
	if r := st.Route("c.example.com"); r.TLS == nil || r.TLS.Name != "c.example.com" {
		t.Errorf("--issue: %+v", r.TLS)
	}
	if cf.originCalls() != 2 {
		t.Error("--issue does not touch the zone certificate")
	}
}

func TestConsolidateDryRunChangesNothing(t *testing.T) {
	e, buf := sandbox(t)
	newFakeCF(t, map[string][]string{"cf-tok": {"example.com"}})
	fixture, err := os.ReadFile("../model/testdata/state-schema4.json")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(e.paths.Lib, 0o700)
	if err := os.WriteFile(e.paths.State, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf", "--token-file", tokenFileFor(t, "cf-tok"))
	before, _ := os.ReadFile(e.paths.State)
	if !strings.Contains(string(before), `"schema": `+strconv.Itoa(state.StateSchema)) {
		t.Fatal("the account add saved the current schema")
	}

	out := run(t, e, buf, ExitOK, "--no-color", "cert", "consolidate", "--dry-run")
	after, _ := os.ReadFile(e.paths.State)
	if string(after) != string(before) {
		t.Fatalf("--dry-run changed state.json")
	}
	for _, want := range []string{"example.com-zone-origin", "3 routes", "app.example.com, api.example.com, shop.example.com",
		"blog.example.org: no DNS account sees its zone", "edge:/opt/example/edge/app.example.com", "dry run — nothing was changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	out = run(t, e, buf, ExitOK, "cert", "consolidate", "--dry-run", "--json")
	var p consolidatePlan
	if err := json.Unmarshal([]byte(out), &p); err != nil || len(p.Groups) != 1 || p.Groups[0].Action != "issue" || p.Groups[0].Trust != "origin" || len(p.Unused) != 3 {
		t.Fatalf("plan JSON: %v\n%s", err, out)
	}
	if after, _ := os.ReadFile(e.paths.State); string(after) != string(before) {
		t.Fatal("--dry-run --json changed state.json")
	}
}

func TestConsolidateMovesRoutesAndRemovesOldCerts(t *testing.T) {
	e, buf, _, _ := routeWorld(t)
	cf := newFakeCF(t, map[string][]string{"cf-tok": {"example.com"}})
	run(t, e, buf, ExitOK, "dns", "account", "add", "--kind", "cloudflare", "--name", "cf", "--token-file", tokenFileFor(t, "cf-tok"))
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	for _, h := range []string{"a.example.com", "b.example.com"} {
		run(t, e, buf, ExitOK, "route", "add", h, "--to", "container:web-1:3000", "--issue", "origin", "--dns", "skip", "--yes")
	}
	st, _ := model.Load(e.paths)
	if len(st.Certs) != 2 || cf.originCalls() != 2 {
		t.Fatalf("two per-host certificates first: %d certs, %d calls", len(st.Certs), cf.originCalls())
	}
	old := st.Cert("ctr:front", "a.example.com").HostCert

	out := run(t, e, buf, ExitOK, "cert", "consolidate", "--remove-old", "--yes")
	if cf.originCalls() != 3 {
		t.Fatalf("one zone certificate issued: %d\n%s", cf.originCalls(), out)
	}
	st, _ = model.Load(e.paths)
	for _, id := range []string{"a.example.com", "b.example.com"} {
		if r := st.Route(id); r.TLS == nil || r.TLS.Name != "example.com-zone-origin" {
			t.Errorf("%s: %+v", id, r.TLS)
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
