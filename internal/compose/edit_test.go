package compose

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unmarked is src without NgiTool's marked lines: what a person wrote.
func unmarked(src []byte) string {
	t := splitText(src)
	var b strings.Builder
	for i := 1; i <= len(t.lines); i++ {
		if !isMarked(t.body(i)) {
			b.WriteString(t.lines[i-1])
		}
	}
	return b.String()
}

func attach(t *testing.T, src string, s NetSpec) string {
	t.Helper()
	ed, err := AddNetwork([]byte(src), s)
	if err != nil {
		t.Fatalf("attach: %v\n%s", err, src)
	}
	return string(ed.After)
}

func detach(t *testing.T, src, svc string) string {
	t.Helper()
	ed, err := RemoveNetwork([]byte(src), svc)
	if err != nil {
		t.Fatalf("detach: %v\n%s", err, src)
	}
	return string(ed.After)
}

var web = NetSpec{Service: "web", Network: "edge", Alias: "shop-web", Keys: []string{"default"}}

// Comments and blank lines everywhere, two-space indent: only marked
// lines are added, and detach gives back the exact original.
func TestEditCommentsAndBlankLines(t *testing.T) {
	src := `# Shop — the storefront.
name: shop   # project name

services:
  # the web front
  web:
    image: "shop-web:1"   # pinned
    build: .

    ports:
      - "127.0.0.1:8080:3000"  # local only

  db:
    image: postgres:17
    # no ports
volumes:
  data: {}

# end
`
	got := attach(t, src, web)
	want := `# Shop — the storefront.
name: shop   # project name

services:
  # the web front
  web:
    networks:  # ngitool: edge network
      default: {}  # ngitool
      ngt_edge:  # ngitool: edge network
        aliases: [shop-web]  # ngitool
    image: "shop-web:1"   # pinned
    build: .

    ports:
      - "127.0.0.1:8080:3000"  # local only

  db:
    image: postgres:17
    # no ports
volumes:
  data: {}

# end
networks:  # ngitool: edge network
  ngt_edge:  # ngitool: edge network
    name: edge  # ngitool
    external: true  # ngitool
`
	if got != want {
		t.Errorf("attach:\n%s\nwant:\n%s", got, want)
	}
	if unmarked([]byte(got)) != src {
		t.Error("lines outside the marked ones changed")
	}
	if !HasNetwork([]byte(got), "web", "edge", "shop-web") || HasNetwork([]byte(src), "web", "edge", "shop-web") {
		t.Error("HasNetwork")
	}
	// Again: nothing to add.
	if ed, err := AddNetwork([]byte(got), web); err != nil || ed.Changed {
		t.Errorf("second attach: %v %v", err, ed)
	}
	if back := detach(t, got, "web"); back != src {
		t.Errorf("detach:\n%s\nwant the original:\n%s", back, src)
	}
}

func TestEditFourSpaceIndentAndExistingMaps(t *testing.T) {
	src := "services:\n    web:\n        image: x\n        networks:\n            back:\n                aliases: [api]\n    db:\n        image: y\nnetworks:\n    back: {}\n"
	got := attach(t, src, NetSpec{Service: "web", Network: "edge", Alias: "shop-web"})
	want := "services:\n    web:\n        image: x\n        networks:\n            ngt_edge:  # ngitool: edge network\n                aliases: [shop-web]  # ngitool\n            back:\n                aliases: [api]\n    db:\n        image: y\nnetworks:\n    ngt_edge:  # ngitool: edge network\n        name: edge  # ngitool\n        external: true  # ngitool\n    back: {}\n"
	if got != want {
		t.Errorf("four spaces:\n%s\nwant:\n%s", got, want)
	}
	if detach(t, got, "web") != src {
		t.Error("detach is not the original")
	}
	// A second service on the same network: the top-level entry is shared
	// and stays until the last one leaves.
	two := attach(t, got, NetSpec{Service: "db", Network: "edge", Alias: "shop-db", Keys: []string{"default"}})
	if strings.Count(two, "name: edge") != 1 || !HasNetwork([]byte(two), "db", "edge", "shop-db") {
		t.Fatalf("second service:\n%s", two)
	}
	one := detach(t, two, "web")
	if !strings.Contains(one, "name: edge") || !HasNetwork([]byte(one), "db", "edge", "shop-db") || HasNetwork([]byte(one), "web", "edge", "shop-web") {
		t.Errorf("web left, db stays:\n%s", one)
	}
	if detach(t, one, "db") != src {
		t.Errorf("both gone:\n%s", detach(t, one, "db"))
	}
}

// The list form cannot hold an alias: it becomes a map, each item keeping
// its original line in the marker, and comes back on detach.
func TestEditListFormNetworks(t *testing.T) {
	src := "services:\n  web:\n    image: x\n    networks:\n      - default\n      - \"back\"   # the API\n    # trailing\n  db:\n    image: y\n    networks:\n    - default\nnetworks:\n  back:\n"
	got := attach(t, src, web)
	for _, s := range []string{
		"      ngt_edge:  # ngitool: edge network\n        aliases: [shop-web]  # ngitool\n",
		"      default: {}  # ngitool: was \"      - default\"\n",
		"      \"back\": {}  # ngitool: was \"      - \\\"back\\\"   # the API\"\n",
		"networks:\n  ngt_edge:  # ngitool: edge network\n    name: edge  # ngitool\n    external: true  # ngitool\n  back:\n",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("list form lacks %q:\n%s", s, got)
		}
	}
	if !HasNetwork([]byte(got), "web", "edge", "shop-web") {
		t.Error("not attached")
	}
	if back := detach(t, got, "web"); back != src {
		t.Errorf("detach:\n%s\nwant:\n%s", back, src)
	}
	// Indentless list (the dash at the key's column): keys go one unit in.
	got = attach(t, src, NetSpec{Service: "db", Network: "edge", Alias: "shop-db"})
	if !strings.Contains(got, "    networks:\n      ngt_edge:  # ngitool: edge network\n        aliases: [shop-db]  # ngitool\n      default: {}  # ngitool: was \"    - default\"\n") {
		t.Errorf("indentless list:\n%s", got)
	}
	if detach(t, got, "db") != src {
		t.Error("indentless detach")
	}
	// The network already listed by its key: it gets the alias in place.
	src2 := "services:\n  web:\n    image: x\n    networks:\n      - default\n      - proxy\nnetworks:\n  proxy:\n    external: true\n    name: edge\n"
	got = attach(t, src2, web)
	if !strings.Contains(got, "      proxy:  # ngitool: was \"      - proxy\"\n        aliases: [shop-web]  # ngitool: edge network\n") || strings.Contains(got, "ngt_edge") {
		t.Errorf("listed already:\n%s", got)
	}
	if detach(t, got, "web") != src2 {
		t.Error("listed already: detach")
	}
}

// An external network named edge under another key is reused, never added twice.
func TestEditReusesAnExistingExternalNetwork(t *testing.T) {
	src := "services:\n  web:\n    image: x\n    networks:\n      default:\n      proxy:\nnetworks:\n  proxy:\n    name: edge\n    external: true\n"
	ed, err := AddNetwork([]byte(src), web)
	if err != nil {
		t.Fatal(err)
	}
	got := string(ed.After)
	if ed.Key != "proxy" || strings.Count(got, "name: edge") != 1 || strings.Contains(got, "ngt_edge") {
		t.Errorf("key %s:\n%s", ed.Key, got)
	}
	if !strings.Contains(got, "      proxy:\n        aliases: [shop-web]  # ngitool: edge network\n") {
		t.Errorf("alias under the existing key:\n%s", got)
	}
	if detach(t, got, "web") != src {
		t.Errorf("detach keeps the person's network entry:\n%s", detach(t, got, "web"))
	}
	// The old external: {name: edge} form and a key that is the name.
	for _, top := range []string{"networks:\n  front:\n    external:\n      name: edge\n", "networks:\n  edge:\n    external: true\n"} {
		s := "services:\n  web:\n    image: x\n" + top
		ed, err := AddNetwork([]byte(s), web)
		if err != nil || strings.Count(string(ed.After), "external") != 1 {
			t.Errorf("%q: %v\n%s", top, err, ed.After)
		}
	}
	// An existing alias list gets one more item.
	s := "services:\n  web:\n    image: x\n    networks:\n      proxy:\n        aliases:\n          - www\nnetworks:\n  proxy:\n    name: edge\n    external: true\n"
	got = attach(t, s, web)
	if !strings.Contains(got, "        aliases:\n          - shop-web  # ngitool: edge network\n          - www\n") || detach(t, got, "web") != s {
		t.Errorf("alias list:\n%s", got)
	}
}

func TestEditCRLFAndNoFinalNewline(t *testing.T) {
	src := "# windows\r\nservices:\r\n  web:\r\n    image: x\r\n"
	got := attach(t, src, web)
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Errorf("a bare LF in a CRLF file:\n%q", got)
	}
	if detach(t, got, "web") != src {
		t.Errorf("CRLF detach:\n%q", detach(t, got, "web"))
	}
	src = "services:\n  web:\n    image: x"
	got = attach(t, src, web)
	if !strings.HasSuffix(got, "external: true  # ngitool") || !strings.Contains(got, "image: x\nnetworks:") {
		t.Errorf("no final newline:\n%q", got)
	}
	if detach(t, got, "web") != src {
		t.Errorf("no final newline, detach:\n%q", detach(t, got, "web"))
	}
}

func TestEditRefusesWhatItWouldGuess(t *testing.T) {
	cases := map[string]string{
		"merge key":    "x-base: &base\n  restart: always\nservices:\n  web:\n    <<: *base\n    image: x\n",
		"anchor":       "services:\n  web: &w\n    image: x\n",
		"flow nets":    "services:\n  web:\n    image: x\n    networks: [default]\n",
		"alias nets":   "x-n: &n\n  default: {}\nservices:\n  web:\n    image: x\n    networks: *n\n",
		"flow service": "services:\n  web: {image: x}\n",
		"two docs":     "services:\n  web:\n    image: x\n---\nservices: {}\n",
	}
	for name, src := range cases {
		_, err := AddNetwork([]byte(src), web)
		var re *RefusedError
		if !errors.As(err, &re) {
			t.Errorf("%s: want a refusal, got %v", name, err)
		}
	}
	if _, err := AddNetwork([]byte("services:\n  db:\n    image: x\n"), web); err == nil || !strings.Contains(err.Error(), "does not define service web") {
		t.Errorf("unknown service: %v", err)
	}
}

// Keys the service had stay when the file gave it no networks: of its own.
func TestEditKeepsTheServicesNetworks(t *testing.T) {
	src := "services:\n  web:\n    image: x\nnetworks:\n  back: {}\n"
	got := attach(t, src, NetSpec{Service: "web", Network: "edge", Alias: "a", Keys: []string{"default", "back", "elsewhere"}})
	if !strings.Contains(got, "      default: {}  # ngitool\n      back: {}  # ngitool\n") || strings.Contains(got, "elsewhere") {
		t.Errorf("keys:\n%s", got)
	}
	if detach(t, got, "web") != src {
		t.Error("detach")
	}
}

func TestEditMounts(t *testing.T) {
	src := "services:\n  proxy:\n    image: nginx\n    volumes:\n      - ./html:/usr/share/nginx/html:ro\n"
	m := MountSpec{Service: "proxy", Source: "/var/lib/ngitool/externalized/shop", Target: "/etc/nginx"}
	ed, err := AddMount([]byte(src), m)
	if err != nil {
		t.Fatal(err)
	}
	got := string(ed.After)
	if !strings.Contains(got, "    volumes:\n      - type: bind  # ngitool: externalized config\n        source: \"/var/lib/ngitool/externalized/shop\"  # ngitool\n        target: \"/etc/nginx\"  # ngitool\n      - ./html") {
		t.Errorf("mount:\n%s", got)
	}
	if again, err := AddMount(ed.After, m); err != nil || again.Changed {
		t.Errorf("second mount: %v", err)
	}
	// Network lines and mount lines are removed separately.
	both := attach(t, got, NetSpec{Service: "proxy", Network: "edge", Alias: "shop-proxy"})
	rm, err := RemoveNetwork([]byte(both), "proxy")
	if err != nil || string(rm.After) != got {
		t.Errorf("network removal touched the mount: %v\n%s", err, rm.After)
	}
	back, err := RemoveMount(ed.After, "proxy")
	if err != nil || string(back.After) != src {
		t.Errorf("mount removal: %v\n%s", err, back.After)
	}
	noVols := "services:\n  proxy:\n    image: nginx\n"
	ed, err = AddMount([]byte(noVols), m)
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := RemoveMount(ed.After, "proxy"); string(back.After) != noVols {
		t.Errorf("mount removal with the header:\n%s", back.After)
	}
	if _, err := AddMount([]byte("services:\n  proxy:\n    image: nginx\n    volumes:\n      - ./conf:/etc/nginx\n"), m); err == nil {
		t.Error("a person's mount over the same target must be refused")
	}
	if _, err := AddMount([]byte("x: &v\n  - a:/b\nservices:\n  proxy:\n    image: nginx\n    volumes: *v\n"), m); err == nil {
		t.Error("anchored volumes must be refused")
	}
}

func TestServiceFileTakesTheImageOrBuild(t *testing.T) {
	dir := t.TempDir()
	base, prod := filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "compose.prod.yaml")
	_ = os.WriteFile(base, []byte("services:\n  web:\n    labels: {a: b}\n  db:\n    image: x\n"), 0o600)
	_ = os.WriteFile(prod, []byte("services:\n  web:\n    build: .\n  only:\n    environment: {}\n"), 0o600)
	for svc, want := range map[string]string{"web": prod, "db": base, "only": prod} {
		if got, err := ServiceFile([]string{base, prod}, svc); err != nil || got != want {
			t.Errorf("%s: %s %v", svc, got, err)
		}
	}
	if _, err := ServiceFile([]string{base, prod}, "nope"); err == nil {
		t.Error("unknown service")
	}
}

// Both override shapes NgiTool no longer writes read back for app inline.
func TestReadOverrideShapes(t *testing.T) {
	prompt4 := `# Managed by NgiTool — the override of app "shop".
# ngitool: {"app":"shop","services":{"web":{"network":"edge","alias":"shop-web","keys":["default","back"]}}}
services:
  "proxy":
    volumes:
      - type: bind
        source: "/var/lib/ngitool/externalized/shop"
        target: "/etc/nginx"
  "web":
    networks:
      "default": {}
      "back": {}
      "ngt_edge":
        aliases: ["shop-web"]
networks:
  "ngt_edge":
    name: "edge"
    external: true
`
	o, err := ReadOverride([]byte(prompt4))
	if err != nil {
		t.Fatal(err)
	}
	w := o.Services["web"]
	if w == nil || len(w.Nets) != 1 || w.Nets[0] != (OverrideNet{Key: "ngt_edge", Network: "edge", Alias: "shop-web"}) || strings.Join(w.Keys, ",") != "default,back" {
		t.Errorf("prompt 4 web: %+v", w)
	}
	if p := o.Services["proxy"]; p == nil || len(p.Mounts) != 1 || p.Mounts[0].Target != "/etc/nginx" || strings.Join(o.Names(), ",") != "proxy,web" {
		t.Errorf("prompt 4 proxy: %+v", p)
	}
	legacy := "# Managed by edge\n# edge: {\"network\":\"edge\",\"services\":{\"api\":{\"alias\":\"shop-api\",\"keys\":[\"default\",\"internal\"]}}}\nservices:\n  api:\n    networks:\n      default: {}\n      internal: {}\n      nginx_edge:\n        aliases: [shop-api]\nnetworks:\n  nginx_edge:\n    name: edge\n    external: true\n"
	o, _ = ReadOverride([]byte(legacy))
	if a := o.Services["api"]; a == nil || a.Nets[0].Key != "nginx_edge" || a.Nets[0].Alias != "shop-api" || strings.Join(a.Keys, ",") != "default,internal" {
		t.Errorf("legacy: %+v", a)
	}
	metaOnly := "# edge: {\"network\":\"edge\",\"services\":{\"web\":{\"alias\":\"shop-web\",\"keys\":[\"default\"]}}}\nservices: {}\n"
	o, _ = ReadOverride([]byte(metaOnly))
	if wb := o.Services["web"]; wb == nil || wb.Nets[0].Network != "edge" || wb.Nets[0].Alias != "shop-web" {
		t.Errorf("meta only: %+v", o.Services)
	}
}
