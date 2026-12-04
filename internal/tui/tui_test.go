package tui

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var t0 = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

// fixture is made-up data: example.com names and invented projects only.
func fixture() *Data {
	up := func(ms int, ago time.Duration) Health {
		return Health{State: HealthUp, Status: 200, Took: time.Duration(ms) * time.Millisecond, At: t0.Add(-ago)}
	}
	edge := "edge:/srv/edge"
	return &Data{
		Taken: t0.Add(-2 * time.Second),
		Routes: []Route{
			{ID: "example.com", Host: "example.com", Instance: edge, Pool: "example_com", Target: "shop/web:80", Method: "round robin",
				Enabled: true, WWW: true, HTTP: "redirect", Cert: "example.com-zone-origin", DNS: "proxied", App: "shop",
				Config: "/srv/edge/conf/sites/example.com.conf", Health: up(42, 2*time.Minute),
				Members: []Member{{Label: "shop/web:80", Kind: "compose-service", App: "shop", Health: up(40, 5*time.Minute)}}},
			{ID: "api.example.com", Host: "api.example.com", Instance: edge, Pool: "api", Target: "api-backend/app:8080, 10.20.0.7:8080",
				Method: "least connections", Enabled: true, HTTP: "redirect", Cert: "example.com-zone-origin", DNS: "proxied", Health: up(118, 2*time.Minute),
				Members: []Member{{Label: "api-backend/app:8080", Health: up(95, time.Minute)}, {Label: "10.20.0.7:8080", Weight: 2, Health: up(140, time.Minute)},
					{Label: "10.20.0.8:8080", Backup: true, Health: Health{State: HealthDown, Detail: "connection refused", At: t0}}}},
			{ID: "api.example.com/v1", Host: "api.example.com", Path: "/v1", Instance: edge, Pool: "api_v1", Target: "host:9000", Method: "round robin",
				Enabled: true, Cert: "example.com-zone-origin", Health: Health{State: HealthDown, Status: 502, At: t0.Add(-2 * time.Minute)},
				Problems: []Problem{{Level: LevelWarn, Text: "apps without a base path redirect-loop on a path mount", Code: "RP-02", Fix: "build the app with basePath /v1, or use a subdomain"}}},
			{ID: "status.example.org", Host: "status.example.org", Instance: edge, Pool: "status_example_org", Target: "static:status",
				Enabled: true, Cert: "status.example.org", DNS: "dns-only", Health: Health{State: HealthStale, Status: 200, At: t0.Add(-72 * time.Hour)}},
			{ID: "grafana.example.net", Host: "grafana.example.net", Instance: edge, Pool: "grafana_example_net", Target: "grafana:3000",
				Enabled: true, Cert: "grafana.example.net", Health: Health{State: HealthNone}},
			{ID: "old.example.com", Host: "old.example.com", Instance: edge, Pool: "old_example_com", Target: "host:8081", Health: Health{State: HealthNone}},
		},
		Apps: []App{
			{Name: "shop", Project: "shop", Dir: "/srv/shop", Files: []string{"/srv/shop/compose.yaml"}, Status: "ok", Up: 2, Total: 2,
				Services: []Service{{Name: "web", State: "running", Health: "healthy", OnProxy: true}, {Name: "worker", State: "running"}},
				Attached: []Attached{{Service: "web", Network: "edge", Alias: "shop-web", File: "/srv/shop/compose.yaml", Key: "ngt_edge", Lines: true}},
				Routes:   []string{"example.com"}, Last: "rebuild", LastAt: t0.Add(-3 * time.Hour)},
			{Name: "api", Project: "api-backend", Dir: "/srv/api", Files: []string{"/srv/api/compose.yaml"}, Status: "detached",
				Why: "a service is off its nginx network (or lacks its alias) — its routes return 502", Up: 1, Total: 1,
				Services: []Service{{Name: "app", State: "running"}}, Routes: []string{"api.example.com"},
				Attached: []Attached{{Service: "app", Network: "edge", Alias: "api-app", File: "/srv/api/compose.yaml", Lines: true}}},
			{Name: "blog", Project: "blog", Dir: "/srv/blog", Files: []string{"/srv/blog/compose.yaml"}, Status: "lines missing", Total: 1,
				Why:      "the network lines NgiTool added to the compose file are gone",
				Services: []Service{{Name: "ghost", State: "exited"}},
				Attached: []Attached{{Service: "ghost", Network: "edge", Alias: "blog-ghost", File: "/srv/blog/compose.yaml"}}},
			{Name: "legacy", Project: "legacy", Dir: "/srv/legacy", Files: []string{"/srv/legacy/docker-compose.yml"}, Override: "/srv/legacy/edge.override.yaml",
				Status: "not attached", Up: 1, Total: 1, Services: []Service{{Name: "site", State: "running"}}},
		},
		Pools: []Pool{
			{Name: "example_com", Instance: edge, Method: "round robin", Scheme: "http", Members: []Member{{Label: "shop/web:80", Health: up(40, time.Minute)}}, Routes: []string{"example.com"}},
			{Name: "api", Instance: edge, Method: "least connections", Scheme: "http", Routes: []string{"api.example.com"},
				Members: []Member{{Label: "api-backend/app:8080", Health: up(95, time.Minute)}, {Label: "10.20.0.8:8080", Backup: true, Health: Health{State: HealthDown}}}},
			{Name: "status_example_org", Instance: edge, Method: "round robin", Scheme: "http", Static: true, Members: []Member{{Label: "static:status"}}},
		},
		Certs: []Cert{
			{Name: "example.com-zone-origin", Instance: edge, Kind: "origin-ca", Issuer: "CloudFlare, Inc.", Names: []string{"example.com", "*.example.com"},
				Zone: "example.com", Trust: "origin", NotAfter: t0.Add(15 * 365 * 24 * time.Hour), AOP: true, Routes: []string{"api.example.com", "example.com"}},
			{Name: "grafana.example.net", Instance: edge, Kind: "letsencrypt", Challenge: "http", Issuer: "Let's Encrypt", Names: []string{"grafana.example.net"},
				NotAfter: t0.Add(12 * 24 * time.Hour), Routes: []string{"grafana.example.net"}},
			{Name: "status.example.org", Instance: edge, Kind: "self-signed", Issuer: "status.example.org", Names: []string{"status.example.org"},
				NotAfter: t0.Add(-3 * 24 * time.Hour)},
		},
		Accounts: []Account{
			{Name: "cf-main", Kind: "cloudflare", Label: "main zones", Saved: true, Secret: "/etc/ngitool/dns/cf-main.json", Status: AccountOK, At: t0.Add(-time.Minute),
				Zones: []Zone{{Name: "example.com", Routes: []string{"example.com", "api.example.com"}}}},
			{Name: "cf-side", Kind: "cloudflare", Saved: true, Secret: "/etc/ngitool/dns/cf-side.json", Status: AccountWarn,
				Detail: "no zone is visible to this token", Zones: []Zone{{Name: "example.org"}}},
			{Name: "do-main", Kind: "digitalocean", Saved: true, Secret: "/etc/ngitool/dns/do-main.json", Status: AccountFail,
				Detail: "DigitalOcean: Unable to authenticate you", Zones: []Zone{{Name: "example.net", Routes: []string{"grafana.example.net"}}}},
		},
		Instances: []Instance{
			{ID: edge, Kind: "edge", State: "running", Version: "nginx/1.29.3", FrontDoor: true, Adopted: true, Layout: "edge", Routes: 6, Edge: "/srv/edge", Conf: "/etc/nginx/edge/nginx.conf"},
			{ID: "compose:shop/web", Kind: "compose", State: "running", Version: "nginx/1.27.4", Write: "the config is inside the image (CONF-06)"},
			{ID: "host:nginx.service", Kind: "host", State: "stopped", Version: "nginx/1.24.0", Write: "stopped"},
		},
		Edges:       []Edge{{Dir: "/srv/edge", Project: "demo-edge", Instance: edge, Services: []Service{{Name: "nginx", State: "running"}, {Name: "certbot", State: "running"}}}},
		FrontDoor:   edge,
		LastApply:   t0.Add(-47 * time.Minute),
		LastApplyOn: edge,
		DockerAt:    t0,
	}
}

// fakeSource answers from fixed data; it runs nothing.
type fakeSource struct {
	data   *Data
	loads  []Refresh
	checks int
}

func (f *fakeSource) Load(_ context.Context, want Refresh) (*Data, error) {
	f.loads = append(f.loads, want)
	return f.data, nil
}

func (f *fakeSource) CheckRoutes(context.Context) ([]RouteCheck, error) {
	f.checks++
	return []RouteCheck{{Route: "example.com", OK: true, Status: 200}, {Route: "api.example.com/v1", Status: 502}}, nil
}

func (f *fakeSource) Doctor(context.Context) ([]Check, error) {
	return []Check{{Label: "Running as root", Status: "ok", Detail: "uid 0"},
		{Label: "Linked apps", Status: "fail", Detail: "api: a service is off its nginx network", Fix: "ngitool app fix api"},
		{Group: "DNS & certificates", Label: "Expiry", Status: "warn", Detail: "grafana.example.net in 12 days", Fix: "ngitool cert renew"}}, nil
}

func dark() *bool { d := true; return &d }

func themed(name string) Theme { return Theme{Color: true, Dark: dark(), Name: name} }

type ran struct{ args [][]string }

func newModel(th Theme, opts ...func(*Options)) (Model, *ran) {
	r := &ran{}
	o := Options{
		Source:  &fakeSource{data: fixture()},
		Theme:   th,
		Now:     func() time.Time { return t0 },
		Run:     func(args []string) tea.Cmd { r.args = append(r.args, args); return nil },
		Version: "v1.0.0",
	}
	for _, f := range opts {
		f(&o)
	}
	return New(o), r
}

func testModel(w, h int, th Theme, opts ...func(*Options)) Model {
	m, _ := newModel(th, opts...)
	return m.Resize(w, h).WithData(fixture())
}

func checkScreen(t *testing.T, name, got string, w, h int) {
	t.Helper()
	lines := strings.Split(got, "\n")
	if len(lines) != h {
		t.Errorf("%s: %d lines, want %d", name, len(lines), h)
	}
	for i, l := range lines {
		if n := ansi.StringWidth(l); n > w {
			t.Errorf("%s: line %d is %d cells wide (> %d): %q", name, i, n, w, l)
		}
	}
	path := filepath.Join("testdata", "golden", name+".txt")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/tui -update)", err)
	}
	if got+"\n" != string(want) {
		t.Errorf("%s differs from %s:\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}

func sizeName(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

var sizes = [][2]int{{80, 24}, {140, 40}}

func TestGoldenThemes(t *testing.T) {
	for _, name := range ui.Themes() {
		for _, sz := range sizes {
			m := testModel(sz[0], sz[1], themed(name))
			checkScreen(t, name+"-"+sizeName(sz[0], sz[1]), m.Render(), sz[0], sz[1])
		}
	}
	checkScreen(t, "ngitool-40x12", testModel(40, 12, themed("ngitool")).Render(), 40, 12)
}

func TestGoldenSections(t *testing.T) {
	for s := range sectionCount {
		m := testModel(120, 32, themed("ngitool"))
		if s == secDoctor {
			m = press(m, "d")
			next, _ := m.Update(doctorDoneMsg{checks: mustDoctor()})
			m = next.(Model)
			m.toast = toast{}
		} else {
			m = press(m, fmt.Sprint(int(s)+1))
		}
		checkScreen(t, "section-"+sectionCmds[s]+"-120x32", m.Render(), 120, 32)
	}
	// The narrow layout: Enter opens the detail full-screen.
	m := press(testModel(50, 20, themed("teal")), "3", "down", "enter")
	checkScreen(t, "detail-50x20", m.Render(), 50, 20)
	// The medium layout: the detail below the list.
	checkScreen(t, "routes-90x30", press(testModel(90, 30, themed("violet")), "2").Render(), 90, 30)
}

func mustDoctor() []Check {
	cs, _ := (&fakeSource{}).Doctor(context.Background())
	return cs
}

func TestGoldenModes(t *testing.T) {
	m := testModel(80, 24, Theme{ASCII: true, Name: "ngitool"})
	checkScreen(t, "ascii-80x24", m.Render(), 80, 24)
	for i, l := range strings.Split(ansi.Strip(m.Render()), "\n") {
		if strings.ContainsFunc(l, func(r rune) bool { return r > 127 }) {
			t.Errorf("ascii line %d: %q", i, l)
		}
	}
	m = testModel(80, 24, Theme{Name: "ngitool"})
	got := m.Render()
	checkScreen(t, "nocolor-80x24", got, 80, 24)
	if strings.Contains(got, "\x1b[3") || strings.Contains(got, "\x1b[38") {
		t.Error("a colour was drawn without colour")
	}
	// Before the background is known: no Surface background.
	m = testModel(80, 24, Theme{Color: true, Name: "violet"})
	if strings.Contains(m.Render(), "\x1b[48;") {
		t.Error("a Surface background was drawn before the background was known")
	}
	ro := testModel(80, 24, themed("ngitool"), func(o *Options) { o.ReadOnly = true })
	checkScreen(t, "readonly-80x24", ro.Render(), 80, 24)
	if !strings.Contains(ansi.Strip(ro.Render()), "read-only") {
		t.Error("no read-only banner")
	}
}

func TestGoldenEmpty(t *testing.T) {
	empty := &Data{Taken: t0}
	m, _ := newModel(themed("ngitool"))
	m = m.Resize(80, 24).WithData(empty)
	checkScreen(t, "empty-80x24", m.Render(), 80, 24)
	if !strings.Contains(ansi.Strip(m.Render()), "No routes yet") || !strings.Contains(ansi.Strip(m.Render()), "ngt") {
		t.Fatal("empty state text or logo")
	}
	m, _ = newModel(Theme{ASCII: true, Name: "ngitool"})
	m = m.Resize(80, 24).WithData(empty)
	checkScreen(t, "empty-ascii-80x24", m.Render(), 80, 24)
	m, _ = newModel(themed("ngitool"))
	m = m.Resize(40, 12).WithData(empty)
	checkScreen(t, "empty-40x12", m.Render(), 40, 12)
	if strings.Contains(ansi.Strip(m.Render()), "╭─────╮") {
		t.Fatal("the logo is drawn in a body under 9 rows")
	}
}

func TestGoldenOverlays(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {40, 12}} {
		w, h := sz[0], sz[1]
		name := func(s string) string { return s + "-" + sizeName(w, h) }
		base := testModel(w, h, themed("ngitool"))
		checkScreen(t, name("cmdbar"), press(base, "/", "t", "h").Render(), w, h)
		checkScreen(t, name("modal-confirm"), press(base, "2", "x").Render(), w, h)
		checkScreen(t, name("modal-rebuild"), press(base, "3", "b").Render(), w, h)
		checkScreen(t, name("modal-help"), press(base, "?").Render(), w, h)
	}
	m := testModel(80, 24, themed("teal"))
	m.showToast("theme: teal", toastInfo)
	checkScreen(t, "toast-80x24", m.Render(), 80, 24)
	m = testModel(140, 40, themed("teal"))
	m.showToast("✖ api.example.com/v1 is down", toastError)
	checkScreen(t, "toast-140x40", m.Render(), 140, 40)
}

// TestEveryWidth renders every section and overlay at every width from 40
// to 200 and a few heights: no line may be wider than the screen.
func TestEveryWidth(t *testing.T) {
	for _, th := range []Theme{themed("violet"), {ASCII: true, Name: "ngitool"}} {
		for w := 40; w <= 200; w += 7 {
			for _, h := range []int{12, 16, 24, 41} {
				base := testModel(w, h, th)
				seqs := [][]string{nil, {"tab"}, {"/"}, {"?"}, {"2", "x"}, {"3", "b"}, {"3", "enter"}, {"a", "p"}}
				for s := 1; s <= 8; s++ {
					seqs = append(seqs, []string{fmt.Sprint(s)}, []string{fmt.Sprint(s), "down", "enter"})
				}
				for _, keys := range seqs {
					m := press(base, keys...)
					lines := strings.Split(m.Render(), "\n")
					if len(lines) != h {
						t.Fatalf("%dx%d %v: %d lines", w, h, keys, len(lines))
					}
					for i, l := range lines {
						if n := ansi.StringWidth(l); n > w {
							t.Fatalf("%dx%d %v line %d: %d cells: %q", w, h, keys, i, n, l)
						}
					}
				}
			}
		}
	}
}

func TestContrast(t *testing.T) {
	for _, name := range ui.Themes() {
		for _, dk := range []bool{true, false} {
			p := ui.ThemePalette(name, dk)
			bg := ui.LightBackground
			if dk {
				bg = ui.DarkBackground
			}
			check := func(role string, fg ui.Hex, min float64, against ui.Hex) {
				if r := ui.ContrastRatio(fg, against); r < min {
					t.Errorf("%s dark=%v: %s %s on %s is %.2f:1, want %.1f:1", name, dk, role, fg, against, r, min)
				}
			}
			for role, fg := range map[string]ui.Hex{"Text": p.Text, "Muted": p.Muted} {
				check(role, fg, 4.5, bg)
				check(role+" on Surface", fg, 4.5, p.Surface)
			}
			for role, fg := range map[string]ui.Hex{"Accent": p.Accent, "AccentSoft": p.AccentSoft, "Faint": p.Faint, "OK": p.OK,
				"Warn": p.Warn, "Err": p.Err, "Key": p.Key, "Danger": p.Danger} {
				check(role, fg, 3, bg)
				if role != "Faint" && role != "AccentSoft" { // never drawn on Surface
					check(role+" on Surface", fg, 3, p.Surface)
				}
			}
		}
	}
	if r := ui.ContrastRatio("#000000", "#FFFFFF"); r < 20.9 || r > 21.1 {
		t.Errorf("black on white: %.2f", r)
	}
}

func TestKeysSectionsAndFilter(t *testing.T) {
	m := testModel(120, 32, themed("ngitool"))
	if m.section != secOverview || len(m.rows) == 0 {
		t.Fatalf("starts on %v with %d problems", m.section, len(m.rows))
	}
	m = press(m, "2")
	if m.section != secRoutes || len(m.rows) != 6 {
		t.Fatalf("2: section %v rows %d", m.section, len(m.rows))
	}
	// Typing filters the current list; the bar opens with the first key.
	m = press(m, "v", "1")
	if !m.barOn || m.filter[secRoutes] != "v1" || len(m.rows) != 1 || m.rows[0].key != "api.example.com/v1" {
		t.Fatalf("filter %q rows %d", m.filter[secRoutes], len(m.rows))
	}
	m = press(m, "enter")
	if m.barOn || m.filter[secRoutes] != "v1" {
		t.Fatal("enter keeps the filter and closes the bar")
	}
	// Another section keeps its own (no) filter.
	m = press(m, "3")
	if len(m.rows) != 4 {
		t.Fatalf("apps rows %d", len(m.rows))
	}
	m = press(m, "2", "esc")
	if m.filter[secRoutes] != "" || len(m.rows) != 6 {
		t.Fatal("esc clears the filter")
	}
	// Movement and the selection following its key across a refresh.
	m = press(m, "down", "down")
	key := m.selectedKey()
	m = m.WithData(fixture())
	if m.selectedKey() != key {
		t.Fatalf("selection moved from %s to %s", key, m.selectedKey())
	}
	m = press(m, "G")
	if m.cursor[secRoutes] != 5 {
		t.Fatal("G goes to the last row")
	}
	// Tab focuses the detail in the wide layout; right/left change section.
	m = press(m, "tab")
	if !m.focusDetail {
		t.Fatal("tab focuses the detail")
	}
	m = press(m, "right")
	if m.section != secApps {
		t.Fatal("right goes to the next section")
	}
	// Enter on an Overview problem goes to its row.
	m = press(m, "1")
	if m.rows[0].jump != "api.example.com/v1" {
		t.Fatalf("first problem %q", m.rows[0].key)
	}
	m = press(m, "enter")
	if m.section != secRoutes || m.selectedKey() != "api.example.com/v1" {
		t.Fatalf("enter went to %v %s", m.section, m.selectedKey())
	}
}

func TestCommandBar(t *testing.T) {
	m := testModel(100, 30, themed("ngitool"))
	m = press(m, "/", "a", "p")
	if ms := m.popupMatches(); len(ms) == 0 || ms[0].name != "apps" {
		t.Fatalf("matches %v", ms)
	}
	m = press(m, "tab")
	if m.bar.Value() != "/apps" {
		t.Fatalf("tab completed to %q", m.bar.Value())
	}
	m = press(m, "enter")
	if m.barOn || m.section != secApps {
		t.Fatal("/apps opens Apps")
	}
	m = press(m, "/", "t", "h", "e", "m", "e", "space", "p", "i", "n", "k", "enter")
	if !m.barOn || !strings.Contains(m.barErr, "unknown theme") {
		t.Fatalf("bad theme error %q", m.barErr)
	}
	m = press(m, "esc")
	saved := ""
	m.opts.SaveTheme = func(n string) error { saved = n; return nil }
	m = press(m, "/", "t", "h", "e", "m", "e", "space", "v", "i", "o", "l", "e", "t")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if m.theme.Name != "violet" || cmd == nil {
		t.Fatal("/theme violet")
	}
	runBatch(cmd)
	if saved != "violet" {
		t.Fatalf("saved %q", saved)
	}
	// A word that is no command filters.
	m = press(m, "2", "/", "z", "z", "q", "enter")
	if m.filter[secRoutes] != "zzq" || len(m.rows) != 0 {
		t.Fatalf("/zzq filter %q", m.filter[secRoutes])
	}
	// /run passes its words through.
	m, r := newModel(themed("ngitool"))
	m = press(m.Resize(100, 30).WithData(fixture()), "/", "r", "u", "n", "space", "r", "o", "u", "t", "e", "space", "l", "s", "enter")
	if len(r.args) != 1 || strings.Join(r.args[0], " ") != "route ls" {
		t.Fatalf("/run ran %v", r.args)
	}
}

// find runs cmd (and a batch's commands, concurrently, for up to 300 ms)
// and returns the first message of type T.
func find[T any](cmd tea.Cmd) *T {
	if cmd == nil {
		return nil
	}
	out := make(chan tea.Msg, 64)
	var run func(c tea.Cmd)
	run = func(c tea.Cmd) {
		msg := c()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, cc := range b {
				if cc != nil {
					go run(cc)
				}
			}
			return
		}
		out <- msg
	}
	go run(cmd)
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case msg := <-out:
			if v, ok := msg.(T); ok {
				return &v
			}
		case <-deadline:
			return nil
		}
	}
}

// runBatch runs a command and every command a batch holds (no ticks).
func runBatch(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					go c() // ticks would block; their results are not needed
				}
			}
		}
	case <-time.After(50 * time.Millisecond):
	}
	time.Sleep(20 * time.Millisecond)
}

func TestActions(t *testing.T) {
	m, r := newModel(themed("ngitool"))
	m = m.Resize(120, 32).WithData(fixture())
	// x opens the confirm, which defaults to No: Enter runs nothing.
	m = press(m, "2", "x")
	if m.mode != modeConfirm || m.confirm.yes {
		t.Fatal("x opens the confirm on No")
	}
	m = press(m, "enter")
	if m.mode != modeList || len(r.args) != 0 {
		t.Fatalf("enter on No ran %v", r.args)
	}
	m = press(m, "x", "right", "enter")
	if len(r.args) != 1 || strings.Join(r.args[0], " ") != "route rm example.com" {
		t.Fatalf("yes ran %v", r.args)
	}
	m = press(m, "x", "y")
	if len(r.args) != 2 {
		t.Fatal("y confirms")
	}
	m = press(m, "x", "esc")
	if len(r.args) != 2 || m.mode != modeList {
		t.Fatal("esc cancels")
	}
	// a, e on Routes; u enables a disabled route only.
	m = press(m, "a", "e")
	if strings.Join(r.args[2], " ") != "route add" || strings.Join(r.args[3], " ") != "route edit example.com" {
		t.Fatalf("a, e ran %v", r.args[2:])
	}
	m = press(m, "G", "u")
	if strings.Join(r.args[4], " ") != "route enable old.example.com" {
		t.Fatalf("u ran %v", r.args[4])
	}
	// b asks about --no-cache, No by default.
	m = press(m, "3", "b", "enter")
	if strings.Join(r.args[5], " ") != "app rebuild shop" {
		t.Fatalf("b ran %v", r.args[5])
	}
	m = press(m, "b", "right", "enter")
	if strings.Join(r.args[6], " ") != "app rebuild shop --no-cache" {
		t.Fatalf("b --no-cache ran %v", r.args[6])
	}
	m = press(m, "u", "l")
	if strings.Join(r.args[7], " ") != "app up shop" || strings.Join(r.args[8], " ") != "app logs shop" {
		t.Fatalf("u, l ran %v", r.args[7:])
	}
	m = press(m, "x", "y")
	if strings.Join(r.args[9], " ") != "app unlink shop" {
		t.Fatalf("x ran %v", r.args[9])
	}
	m = press(m, "6", "x", "y", "5", "x", "y")
	if strings.Join(r.args[10], " ") != "dns account rm cf-main" || strings.Join(r.args[11], " ") != "cert rm example.com-zone-origin" {
		t.Fatalf("dns, cert rm ran %v", r.args[10:])
	}
	m = press(m, "2", "r")
	if strings.Join(r.args[12], " ") != "reload edge:/srv/edge" {
		t.Fatalf("r ran %v", r.args[12])
	}
	// A key with nothing to do here says so instead of running anything.
	n := len(r.args)
	m = press(m, "8", "x")
	if len(r.args) != n || m.toast.text == "" {
		t.Fatal("x on Doctor")
	}
	// y copies the selection.
	m = press(m, "2")
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if cmd == nil || !strings.Contains(next.(Model).toast.text, "example.com") {
		t.Fatal("y copies the host")
	}
}

func TestReadOnly(t *testing.T) {
	m, r := newModel(themed("ngitool"), func(o *Options) { o.ReadOnly = true; o.ReadOnlyWhy = "actions need root: run sudo ngitool" })
	m = m.Resize(100, 30).WithData(fixture())
	for _, k := range []string{"x", "a", "e", "r", "c"} {
		m = press(m, "2", k)
		if m.mode != modeList || len(r.args) != 0 || !strings.Contains(m.toast.text, "root") {
			t.Fatalf("%s in read-only: mode %v ran %v toast %q", k, m.mode, r.args, m.toast.text)
		}
	}
	// Reading stays: logs and doctor.
	m = press(m, "3", "l")
	if len(r.args) != 1 {
		t.Fatal("logs need no root")
	}
	if !strings.Contains(strings.Join(m.hints(), " "), "read-only") {
		t.Fatal("the footer says read-only")
	}
}

func TestBackgroundWork(t *testing.T) {
	src := &fakeSource{data: fixture()}
	m := testModel(100, 30, themed("ngitool"), func(o *Options) { o.Source = src })
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = next.(Model)
	if !m.checking || cmd == nil || !m.needAnim() {
		t.Fatal("c starts a check with the spinner")
	}
	msg := find[checkDoneMsg](cmd)
	if src.checks != 1 || msg == nil {
		t.Fatal("the check ran")
	}
	next, _ = m.Update(*msg)
	m = next.(Model)
	if m.checking || !strings.Contains(m.toast.text, "1 up, 1 down") {
		t.Fatalf("after the check: %v %q", m.checking, m.toast.text)
	}
	// d runs doctor and shows its rows in the Doctor section.
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = next.(Model)
	if m.section != secDoctor || !m.doctoring {
		t.Fatal("d")
	}
	next, _ = m.Update(*find[doctorDoneMsg](cmd))
	m = next.(Model)
	if len(m.rows) != 3 || m.doctoring {
		t.Fatalf("doctor rows %d", len(m.rows))
	}
	// The doctor's failure is a problem on the Overview.
	found := false
	for _, p := range m.problems() {
		found = found || strings.HasPrefix(p.Text, "doctor: Linked apps")
	}
	if !found {
		t.Fatal("doctor failures reach the Overview")
	}
	// Loads: state at once; the cadence starts docker, scan and DNS.
	src.loads = nil
	m.lastAt = [loadKinds]time.Time{}
	m.loading = [loadKinds]bool{}
	cmd = m.due()
	if cmd == nil {
		t.Fatal("due")
	}
}

func TestPulseAndToastOnChange(t *testing.T) {
	m := testModel(100, 30, themed("ngitool"))
	if len(m.pulses) != 0 || m.toast.text != "" {
		t.Fatal("the first data pulses nothing")
	}
	d := fixture()
	d.Routes[0].Health = Health{State: HealthDown, Status: 502}
	d.Apps[0].Status = "detached"
	next, _ := m.Update(dataMsg{kind: loadState, data: d})
	m = next.(Model)
	if _, ok := m.pulses["route:example.com"]; !ok {
		t.Fatalf("pulses %v", m.pulses)
	}
	if _, ok := m.pulses["app:shop"]; !ok {
		t.Fatal("an app that left its network pulses")
	}
	if !m.pulseOn("route:example.com", t0) || m.pulseOn("route:example.com", t0.Add(pulseStep)) || m.pulseOn("route:example.com", t0.Add(pulseFor)) {
		t.Fatal("pulse phases")
	}
	if m.toast.text == "" || !m.animPending {
		t.Fatal("a toast and the animation tick")
	}
	next, _ = m.Update(toastMsg{id: m.toastID})
	if next.(Model).toast.text != "" {
		t.Fatal("the toast did not expire")
	}
	// Reduced motion: no pulses.
	m = testModel(100, 30, themed("ngitool"), func(o *Options) { o.NoMotion = true })
	next, _ = m.Update(dataMsg{kind: loadState, data: d})
	if len(next.(Model).pulses) != 0 {
		t.Fatal("pulses with reduced motion")
	}
	// No app notices before docker answered.
	m, _ = newModel(themed("ngitool"))
	first := fixture()
	first.DockerAt = time.Time{}
	first.Apps[0].Status = "stopped"
	m = m.Resize(100, 30).WithData(first)
	next, _ = m.Update(dataMsg{kind: loadDocker, data: d})
	if _, ok := next.(Model).pulses["app:shop"]; ok {
		t.Fatal("an app pulsed on the first docker answer")
	}
}

func TestMouse(t *testing.T) {
	m := testModel(120, 32, themed("ngitool"))
	// A click on the "3 Apps" tab.
	x := m.lay.tabHits[secApps][0] + 1
	next, _ := m.Update(tea.MouseClickMsg{X: x, Y: m.lay.tabs.y, Button: tea.MouseLeft})
	m = next.(Model)
	if m.section != secApps {
		t.Fatalf("tab click: section %v", m.section)
	}
	// A click on the third row selects it; the wheel moves.
	next, _ = m.Update(tea.MouseClickMsg{X: 3, Y: m.lay.list.y + 3, Button: tea.MouseLeft})
	m = next.(Model)
	if m.cursor[secApps] != 2 {
		t.Fatalf("row click: cursor %d", m.cursor[secApps])
	}
	next, _ = m.Update(tea.MouseWheelMsg{X: 3, Y: m.lay.list.y + 3, Button: tea.MouseWheelUp})
	if next.(Model).cursor[secApps] != 1 {
		t.Fatal("wheel")
	}
}

func TestPrefs(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if p, _ := PrefsPath(env(map[string]string{"XDG_CONFIG_HOME": "/x"}), "/home/u"); p != "/x/ngitool/tui.json" {
		t.Fatal(p)
	}
	if p, _ := PrefsPath(env(nil), "/home/u"); p != "/home/u/.config/ngitool/tui.json" {
		t.Fatal(p)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg", "ngitool", "tui.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"future": 1, "theme": "teal"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme(path, "violet"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"future": 1`) || !strings.Contains(string(b), `"violet"`) {
		t.Fatalf("saved %s", b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	p, err := LoadPrefs(path)
	if err != nil || p.Theme != "violet" {
		t.Fatal(p, err)
	}
	// --theme, then NGITOOL_THEME, then the file, then the default.
	for _, c := range []struct{ flag, env, file, want string }{
		{"teal", "violet", "ngitool", "teal"}, {"", "violet", "teal", "violet"}, {"", "", "teal", "teal"}, {"", "", "", "ngitool"},
		{"pink", "", "teal", "teal"},
	} {
		got, warn := ResolveTheme(c.flag, c.env, Prefs{Theme: c.file}, nil)
		if got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
		if c.flag == "pink" && !strings.Contains(warn, "pink") {
			t.Error("a bad theme warns")
		}
	}
}

func BenchmarkRender(b *testing.B) {
	m := testModel(140, 40, themed("ngitool"))
	b.ResetTimer()
	for b.Loop() {
		_ = m.View()
	}
}
