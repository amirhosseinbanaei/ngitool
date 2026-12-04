package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/apply"
	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/compose"
	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/paths"
	"github.com/amirhosseinbanaei/NgiTool/internal/tui"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
	"github.com/amirhosseinbanaei/NgiTool/internal/version"
)

// The dashboard (prompt 8): `ngitool` with no arguments on a terminal, and
// `ngitool tui`. internal/tui draws it; this file feeds it (dashSource) and
// starts it. Every action it offers launches this binary again.

func tuiCmd(e *env) *cobra.Command {
	var interval time.Duration
	var theme string
	c := &cobra.Command{
		Use:   "tui",
		Short: "the full-screen dashboard (what ngitool with no arguments opens)",
		Long: "Routes, apps, pools, certificates, DNS accounts, instances and doctor in one screen, refreshed as they\n" +
			"change. Every action runs the matching ngitool command, with its own wizard, diff and confirm.\n" +
			"Themes: " + strings.Join(ui.Themes(), ", ") + " (t switches and saves it in ~/.config/ngitool/tui.json).\n" +
			"Without root it is read-only. Off a terminal it refuses; the commands are the way there.",
		Annotations: map[string]string{annGroup: "dashboard", annSynopsis: "tui [--interval D] [--theme T]"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return e.runTUI(interval, theme)
		},
	}
	c.Flags().DurationVar(&interval, "interval", 2*time.Second, "how often state.json is read again")
	c.Flags().StringVar(&theme, "theme", "", "theme: "+strings.Join(ui.Themes(), ", ")+" (NGITOOL_THEME)")
	return c
}

func menuCmd(e *env) *cobra.Command {
	return &cobra.Command{
		Use:         "menu",
		Short:       "the classic menu: groups, then their commands",
		Annotations: map[string]string{annGroup: "dashboard", annSynopsis: "menu"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !ui.CanPrompt() {
				return e.root.Help()
			}
			return runMenu(e)
		},
	}
}

// runTUI starts the dashboard. Colour is off with NO_COLOR, --no-color or
// TERM=dumb (which also means ASCII); pulses are off then and with
// NGITOOL_REDUCED_MOTION=1.
func (e *env) runTUI(interval time.Duration, themeFlag string) error {
	if !ui.CanPrompt() {
		return &ExitError{Code: ExitFail, Msg: "the dashboard needs an interactive terminal — off one, use the commands (ngitool help)"}
	}
	_, nc := os.LookupEnv("NO_COLOR")
	dumb := os.Getenv("TERM") == "dumb"
	noColor := e.noColor || nc || dumb
	th := tui.Theme{Color: !noColor, ASCII: dumb || os.Getenv("NGITOOL_ASCII") == "1"}
	home, _ := os.UserHomeDir()
	prefsPath, perr := tui.PrefsPath(os.Getenv, home)
	var prefs tui.Prefs
	if perr == nil {
		prefs, perr = tui.LoadPrefs(prefsPath)
	}
	var warn string
	th.Name, warn = tui.ResolveTheme(themeFlag, os.Getenv("NGITOOL_THEME"), prefs, perr)
	var save func(string) error
	if prefsPath != "" {
		save = func(name string) error { return tui.SaveTheme(prefsPath, name) }
	}
	self, err := paths.Executable()
	if err != nil {
		return err
	}
	readOnly := os.Geteuid() != 0
	m := tui.New(tui.Options{
		Source:      newDashSource(e),
		Interval:    interval,
		Theme:       th,
		Command:     func(args ...string) *exec.Cmd { return exec.Command(self, args...) },
		SaveTheme:   save,
		ReadOnly:    readOnly,
		ReadOnlyWhy: "actions need root: run sudo ngitool",
		Warning:     warn,
		NoMotion:    noColor || os.Getenv("NGITOOL_REDUCED_MOTION") == "1",
		Version:     version.Version,
	})
	// While the dashboard runs: nothing from the CLI kit reaches the screen,
	// nothing it returns carries colour (and it never asks the terminal for
	// its background), and Ctrl-C in a launched command stops only that
	// command.
	ui.SetColor(false)
	ui.AssumeDark(true)
	out, errw := ui.Out, ui.Errw
	ui.Out, ui.Errw = io.Discard, io.Discard
	holdInterrupt.Store(true)
	defer func() {
		holdInterrupt.Store(false)
		ui.Out, ui.Errw = out, errw
		ui.Init(e.noColor)
	}()
	opts := []tea.ProgramOption{}
	if noColor {
		opts = append(opts, tea.WithColorProfile(colorprofile.ASCII))
	}
	if _, err := tea.NewProgram(m, opts...).Run(); err != nil {
		return errors.New("dashboard: " + err.Error())
	}
	return nil
}

// dashSource is the dashboard's data: state.json read without the lock,
// the health cache, certificate files, and the last docker, scan and DNS
// results, each refreshed only when asked.
type dashSource struct {
	e  *env
	mu sync.Mutex

	ctrs      []compose.Ctr
	dockerErr error
	dockerAt  time.Time

	rep    *discover.Report
	scanAt time.Time

	verify map[string]verifyRow
	dnsAt  time.Time
}

func newDashSource(e *env) *dashSource { return &dashSource{e: e} }

// Load refreshes what want asks for, then composes everything.
func (s *dashSource) Load(ctx context.Context, want tui.Refresh) (*tui.Data, error) {
	e := s.e
	if want.Docker {
		ctrs, err := appContainers(ctx)
		s.mu.Lock()
		s.ctrs, s.dockerErr, s.dockerAt = ctrs, err, time.Now()
		s.mu.Unlock()
	}
	if want.Scan {
		e.memo.mu.Lock()
		e.memo.rep = nil
		e.memo.mu.Unlock()
		rep := e.report(ctx, want.Fresh, false)
		s.mu.Lock()
		s.rep, s.scanAt = rep, time.Now()
		s.mu.Unlock()
	}
	st, err := model.Load(e.paths)
	if err != nil {
		return nil, err
	}
	if want.DNS {
		res := map[string]verifyRow{}
		for _, a := range e.accounts(ctx, st, false) {
			if a.Kind == "manual" {
				continue
			}
			res[a.label()] = verifyAccount(ctx, a)
		}
		s.mu.Lock()
		s.verify, s.dnsAt = res, time.Now()
		s.mu.Unlock()
	}
	s.mu.Lock()
	if s.rep == nil {
		// Until the first scan: the last one on disk, however old.
		if r, ok := discover.LoadCache(e.paths.ScanCache, 7*24*time.Hour, time.Now()); ok {
			s.rep = r
		}
	}
	ctrs, dockerErr, rep, verify := s.ctrs, s.dockerErr, s.rep, s.verify
	d := &tui.Data{Taken: time.Now(), DockerAt: s.dockerAt, ScanAt: s.scanAt, DNSAt: s.dnsAt}
	s.mu.Unlock()
	if dockerErr != nil {
		d.Notes = append(d.Notes, "docker: "+firstLine(dockerErr.Error()))
	}
	h := apply.LoadHealth(e.paths.Cache)
	now := time.Now()
	for _, r := range st.Routes {
		d.Routes = append(d.Routes, dashRoute(st, rep, h, r, now))
	}
	for _, a := range st.Apps {
		d.Apps = append(d.Apps, dashApp(st, a, ctrs))
	}
	for _, p := range st.Pools {
		d.Pools = append(d.Pools, dashPool(st, h, p))
	}
	for _, c := range st.Certs {
		d.Certs = append(d.Certs, dashCert(st, c))
	}
	d.Accounts = s.dashAccounts(ctx, st, verify)
	if rep != nil {
		for _, in := range rep.Instances {
			d.Instances = append(d.Instances, dashInstance(st, &in))
			if in.FrontDoor && d.FrontDoor == "" {
				d.FrontDoor = in.ID
			}
		}
	}
	for _, ed := range st.Edges {
		de := tui.Edge{Dir: ed.Dir, Project: ed.Project, Instance: ed.Instance}
		for _, c := range ctrs {
			if c.Project == ed.Project {
				de.Services = append(de.Services, tui.Service{Name: c.Service, State: c.State, Health: c.Health})
			}
		}
		d.Edges = append(d.Edges, de)
	}
	for _, a := range st.Instances {
		snaps, err := apply.Snapshots(e.paths.Backups, a.ID)
		if err == nil && len(snaps) > 0 && snaps[0].At.After(d.LastApply) {
			d.LastApply, d.LastApplyOn = snaps[0].At, a.ID
		}
	}
	return d, nil
}

func dashHealth(pr apply.Probe, ok bool, now time.Time) tui.Health {
	switch {
	case !ok || pr.At.IsZero():
		return tui.Health{State: tui.HealthNone}
	case pr.Skipped != "":
		return tui.Health{State: tui.HealthSkipped, At: pr.At, Detail: pr.Skipped}
	case pr.Reached && pr.Err == "":
		h := tui.Health{State: tui.HealthUp, Status: pr.Status, Took: pr.Took, At: pr.At}
		if staleProbe(pr, now) {
			h.State = tui.HealthStale
		}
		return h
	}
	return tui.Health{State: tui.HealthDown, Status: pr.Status, Took: pr.Took, At: pr.At, Detail: shortErr(pr.Err)}
}

func dashMembers(h *apply.Health, p *model.Pool) []tui.Member {
	if p == nil {
		return nil
	}
	var out []tui.Member
	for _, mb := range p.Members {
		tm := tui.Member{Label: mb.Label(), Kind: mb.Kind, Weight: mb.Weight, Backup: mb.Backup, Down: mb.Down, App: mb.App,
			Health: tui.Health{State: tui.HealthNone}}
		if mh, ok := h.Members[p.Name+" "+mb.Label()]; ok && !mh.At.IsZero() {
			tm.Health = tui.Health{State: tui.HealthUp, Status: mh.Status, Took: mh.Took, At: mh.At}
			if !mh.OK {
				tm.Health.State, tm.Health.Detail = tui.HealthDown, shortErr(mh.Err)
			} else if time.Since(mh.At) > StaleAfter {
				tm.Health.State = tui.HealthStale
			}
		}
		out = append(out, tm)
	}
	return out
}

func dashRoute(st *model.State, rep *discover.Report, h *apply.Health, r model.Route, now time.Time) tui.Route {
	p := st.Pool(r.Pool)
	pr, ok := h.Routes[r.ID]
	tr := tui.Route{ID: r.ID, Host: r.Host, Path: r.Path, Instance: r.Instance, Pool: r.Pool, Target: model.Describe(p),
		Enabled: r.Enabled, WWW: r.WWW, HTTP: r.HTTP, DNS: r.DNS, Health: dashHealth(pr, ok, now), Members: dashMembers(h, p)}
	if p != nil {
		tr.Method = p.MethodText()
		for _, mb := range p.Members {
			if mb.App != "" {
				tr.App = mb.App
			}
		}
	}
	if r.TLS != nil {
		tr.Cert = r.TLS.Name
	}
	if a := st.Adopted(r.Instance); a != nil && a.HostRoot != "" {
		dir := "servers"
		if a.Layout == model.LayoutEdge {
			dir = "sites"
		}
		tr.Config = filepath.Join(a.HostRoot, dir, r.Host+".conf")
		if r.Path != "" {
			tr.Config = filepath.Join(a.HostRoot, "locations", r.Host) + "/"
		}
	}
	if rep != nil {
		rc := r
		for _, pb := range model.CheckRoute(st, rep, &rc) {
			level := tui.LevelError
			switch pb.Level {
			case model.LevelWarn:
				level = tui.LevelWarn
			case model.LevelNote:
				level = tui.LevelNote
			}
			if !pb.IsError() && level == tui.LevelError {
				level = tui.LevelWarn
			}
			tr.Problems = append(tr.Problems, tui.Problem{Level: level, Text: ui.Strip(pb.Msg), Code: pb.Code, Fix: ui.Strip(pb.Fix)})
		}
	}
	return tr
}

func dashApp(st *model.State, a compose.App, ctrs []compose.Ctr) tui.App {
	v := appView(st, a, ctrs)
	ta := tui.App{Name: a.Name, Project: a.Project, Dir: a.WorkingDir, Files: a.Files, Override: a.LegacyOverride,
		Status: v.Drift.Status, Why: v.Drift.Why, Note: v.Drift.Note, Up: v.Drift.Up, Total: v.Drift.Total, Routes: v.Routes}
	if v.Unverified {
		ta.Note = strings.TrimSpace(ta.Note + " " + UnverifiedWhy)
	}
	byService := map[string]compose.Ctr{}
	for _, c := range ctrs {
		if c.Project == a.Project {
			byService[c.Service] = c
		}
	}
	for _, svc := range v.Services {
		ts := tui.Service{Name: svc}
		if c, ok := byService[svc]; ok {
			ts.State, ts.Health = c.State, c.Health
			if at, ok := a.Attached[svc]; ok && c.Running && contains(c.Networks, at.Network) &&
				(c.Aliases == nil || contains(c.Aliases[at.Network], at.Alias)) {
				ts.OnProxy = true
			}
		}
		ta.Services = append(ta.Services, ts)
	}
	gone := map[string]bool{}
	for _, s := range a.LinesGone() {
		gone[s] = true
	}
	var svcs []string
	for svc := range a.Attached {
		svcs = append(svcs, svc)
	}
	sort.Strings(svcs)
	for _, svc := range svcs {
		at := a.Attached[svc]
		ta.Attached = append(ta.Attached, tui.Attached{Service: svc, Network: at.Network, Alias: at.Alias, File: at.File, Key: at.Key,
			Manual: at.Manual, Lines: at.File != "" && !gone[svc]})
	}
	if a.Last != nil {
		ta.Last = a.Last.Action
		if !a.Last.OK {
			ta.Last += " (failed)"
		}
		ta.LastAt, _ = time.Parse(time.RFC3339, a.Last.At)
	}
	return ta
}

func dashPool(st *model.State, h *apply.Health, p model.Pool) tui.Pool {
	tp := tui.Pool{Name: p.Name, Instance: p.Instance, Method: p.MethodText(), Scheme: p.Scheme, Static: p.Static(),
		Members: dashMembers(h, &p), Previous: len(p.Previous)}
	for _, r := range st.RoutesOf(p.Name) {
		tp.Routes = append(tp.Routes, r.ID)
	}
	return tp
}

func dashCert(st *model.State, c model.Cert) tui.Cert {
	tc := tui.Cert{Name: c.Name, Instance: c.Instance, Kind: c.Kind, Issuer: certs.Label(c.Kind, c.Challenge), Challenge: c.Challenge,
		Names: c.Names, AOP: c.AOP, Routes: st.CertUsers(c.Instance, c.Name)}
	tc.Zone, tc.Trust = st.ZoneCertOf(c.Name)
	if c.HostCert != "" {
		info, err := certs.InspectFile(c.HostCert)
		if err != nil {
			tc.Err = firstLine(err.Error())
		} else {
			tc.NotAfter, tc.Issuer = info.NotAfter, info.Issuer
			if len(info.Names) > 0 {
				tc.Names = info.Names
			}
		}
	}
	return tc
}

func (s *dashSource) dashAccounts(ctx context.Context, st *model.State, verify map[string]verifyRow) []tui.Account {
	var out []tui.Account
	for _, a := range s.e.accounts(ctx, st, false) {
		ta := tui.Account{Name: a.label(), Kind: a.Kind, Label: a.Label, Saved: a.implicit == "", Secret: a.Secret, Status: tui.AccountUnknown}
		if !ta.Saved {
			ta.Secret = a.implicit
		}
		if v, ok := verify[a.label()]; ok {
			s.mu.Lock()
			ta.At = s.dnsAt
			s.mu.Unlock()
			switch {
			case !v.OK:
				ta.Status, ta.Detail = tui.AccountFail, ui.Strip(v.Error)
			case len(v.Missing) > 0:
				ta.Status, ta.Detail = tui.AccountWarn, ui.Strip(strings.Join(v.Missing, "; "))
			default:
				ta.Status = tui.AccountOK
			}
		}
		for _, zn := range st.DomainsOf(a.Name) {
			z := tui.Zone{Name: zn}
			if d := st.Domain(zn); d != nil {
				for _, c := range []string{d.Certs.Origin, d.Certs.Public} {
					if c != "" {
						z.Certs = append(z.Certs, c)
					}
				}
			}
			for _, r := range st.Routes {
				if r.Host == zn || strings.HasSuffix(r.Host, "."+zn) {
					z.Routes = append(z.Routes, r.ID)
				}
			}
			ta.Zones = append(ta.Zones, z)
		}
		out = append(out, ta)
	}
	return out
}

func dashInstance(st *model.State, in *discover.Instance) tui.Instance {
	ti := tui.Instance{ID: in.ID, Kind: in.Kind, State: in.State, Version: in.Version, FrontDoor: in.FrontDoor, Conf: in.Conf,
		Routes: len(st.RoutesOn(in.ID))}
	if m, ok := strings.CutPrefix(in.ManagedBy, "other:"); ok {
		ti.Managed = m
	}
	if a := st.Adopted(in.ID); a != nil {
		ti.Adopted, ti.Layout = true, a.Layout
	}
	if !in.Caps.Write.OK {
		ti.Write = in.Caps.Write.Reason
	}
	if ed := st.EdgeOf(in.ID); ed != nil {
		ti.Edge = ed.Dir
	}
	return ti
}

// CheckRoutes is `ngitool route check`: it writes only the health cache.
func (s *dashSource) CheckRoutes(ctx context.Context) ([]tui.RouteCheck, error) {
	rows, err := s.e.checkRoutes(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := make([]tui.RouteCheck, len(rows))
	for i, r := range rows {
		out[i] = tui.RouteCheck{Route: r.Route, OK: r.OK, Status: r.Status, Error: r.Error, Skip: r.Skipped}
	}
	return out, nil
}

// Doctor is `ngitool doctor`.
func (s *dashSource) Doctor(ctx context.Context) ([]tui.Check, error) {
	results := runChecks(ctx, s.e)
	out := make([]tui.Check, len(checks))
	for i, ch := range checks {
		r := results[i]
		out[i] = tui.Check{Group: ch.Group, Label: ch.Label, Status: r.Status.String(), Detail: ui.Strip(r.Detail), Fix: ui.Strip(r.Fix)}
	}
	return out, nil
}
