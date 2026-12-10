package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

func TestRouteWWW(t *testing.T) {
	e, buf, conf, _ := routeWorld(t)
	run(t, e, buf, ExitOK, "instance", "adopt", "ctr:front", "--yes")
	apex, apexKey := originFiles(t, "example.com")
	run(t, e, buf, ExitOK, "route", "add", "example.com", "--to", "container:web-1:3000", "--dns-host", "other",
		"--issue", "custom", "--cert-file", apex, "--key-file", apexKey, "--yes")
	server := filepath.Join(conf, "ngitool/servers/example.com.conf")

	// The certificate covers example.com only: www needs another one.
	out := run(t, e, buf, ExitFail, "route", "www", "example.com", "serve", "--yes")
	if !strings.Contains(out, "does not cover") || !strings.Contains(out, "--issue letsencrypt") {
		t.Errorf("www without a covering certificate names the fix (RP-18):\n%s", out)
	}
	run(t, e, buf, ExitUsage, "route", "www", "example.com", "maybe")

	both, bothKey := originFiles(t, "example.com", "www.example.com")
	out = run(t, e, buf, ExitOK, "route", "www", "example.com", "redirect", "--issue", "custom", "--cert-file", both, "--key-file", bothKey, "--yes")
	if !strings.Contains(out, "www.example.com redirects here") || !strings.Contains(out, "unused now — remove it: ngitool cert rm example.com") {
		t.Errorf("the plan says www redirects:\n%s", out)
	}
	b, _ := os.ReadFile(server)
	if !strings.Contains(string(b), "server_name www.example.com;") || !strings.Contains(string(b), "return 301 https://example.com$request_uri;") ||
		strings.Contains(string(b), "server_name example.com www.example.com;") {
		t.Fatalf("redirect: www has its own server that redirects to the apex:\n%s", b)
	}
	st, _ := model.Load(e.paths)
	r := st.Route("example.com")
	if r == nil || r.WWWMode() != model.WWWToApex || r.TLS == nil || !model.Covers(r.TLS.Names, "www.example.com") {
		t.Fatalf("state: %+v", r)
	}
	if r.Pool != "example_com" || len(st.Pools) != 1 {
		t.Errorf("the pool stays: %+v %+v", r, st.Pools)
	}

	// The certificate now covers both: serve needs no flag.
	run(t, e, buf, ExitOK, "route", "www", "example.com", "serve", "--yes")
	b, _ = os.ReadFile(server)
	if !strings.Contains(string(b), "server_name example.com www.example.com;") || strings.Contains(string(b), "return 301 https://example.com") {
		t.Fatalf("serve: one server for both names:\n%s", b)
	}
	out = run(t, e, buf, ExitOK, "route", "www", "example.com", "serve")
	if !strings.Contains(out, "nothing to change") {
		t.Errorf("same mode again changes nothing:\n%s", out)
	}
	out = run(t, e, buf, ExitOK, "--no-color", "route", "ls")
	if !strings.Contains(out, "example.com + www") {
		t.Errorf("route ls shows www:\n%s", out)
	}

	run(t, e, buf, ExitOK, "route", "www", "example.com", "off", "--yes")
	b, _ = os.ReadFile(server)
	if strings.Contains(string(b), "www.example.com") {
		t.Fatalf("off: www is gone:\n%s", b)
	}

	// route add and edit take the same answers as flags.
	run(t, e, buf, ExitOK, "route", "edit", "example.com", "--www-redirect", "--yes")
	st, _ = model.Load(e.paths)
	if r := st.Route("example.com"); r == nil || r.WWWMode() != model.WWWToApex {
		t.Fatalf("edit --www-redirect: %+v", r)
	}
	run(t, e, buf, ExitUsage, "route", "edit", "example.com", "--www", "--no-www", "--yes")
	run(t, e, buf, ExitUsage, "route", "add", "example.com/blog", "--to", "container:web-2:3000", "--www", "--yes")
	run(t, e, buf, ExitOK, "route", "add", "plain.example.org", "--to", "container:web-2:3000", "--dns-host", "other", "--www-redirect", "--yes")
	b, _ = os.ReadFile(filepath.Join(conf, "ngitool/servers/plain.example.org.conf"))
	if !strings.Contains(string(b), "return 301 http://plain.example.org$request_uri;") {
		t.Errorf("an HTTP-only route redirects www over http:\n%s", b)
	}
}
