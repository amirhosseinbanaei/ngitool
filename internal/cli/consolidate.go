package cli

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// consolidateGroup is one zone certificate and the routes moving to it:
// one per instance, zone and trust.
type consolidateGroup struct {
	Instance string   `json:"instance"`
	Zone     string   `json:"zone"`
	Trust    string   `json:"trust"`
	Account  string   `json:"account"`
	Cert     string   `json:"certificate,omitempty"`
	Action   string   `json:"action"` // use, adopt, issue, reissue, blocked
	Why      string   `json:"why,omitempty"`
	Names    []string `json:"names,omitempty"`
	Routes   []string `json:"routes"`
	hosts    []string
	acct     *dnsAcct
	zone     *model.Zone
}

// consolidatePlan is what `cert consolidate` would do.
type consolidatePlan struct {
	Groups []*consolidateGroup `json:"groups"`
	Kept   []string            `json:"kept"`   // routes that keep their certificate, with why
	Unused []string            `json:"unused"` // per-host certificates no route uses afterwards (instance/name)
}

func (e *env) planConsolidate(ctx context.Context, st *model.State, zoneFilter string) *consolidatePlan {
	p := &consolidatePlan{Kept: []string{}, Unused: []string{}}
	owners := map[string][2]any{} // host's zone key → account, zone
	groups := map[string]*consolidateGroup{}
	moved := map[string]bool{}
	for _, r := range st.Routes {
		if r.TLS == nil {
			continue
		}
		key := firstNonEmpty(certs.DomainOf(r.Host, st.DomainNames()), r.Host)
		o, ok := owners[key]
		if !ok {
			a, z, err := e.zoneOwner(ctx, st, r.Host, "")
			if err != nil {
				p.Kept = append(p.Kept, r.ID+": "+err.Error())
				continue
			}
			o = [2]any{a, z}
			owners[key] = o
		}
		acct, _ := o[0].(*dnsAcct)
		zone, _ := o[1].(*model.Zone)
		if zoneFilter != "" && (zone == nil || zone.Name != zoneFilter) && certs.DomainOf(r.Host, []string{zoneFilter}) == "" {
			continue
		}
		if acct == nil || zone == nil {
			p.Kept = append(p.Kept, r.ID+": no DNS account sees its zone (per-host certificate stays)")
			continue
		}
		if d, _ := st.ZoneCertOf(r.TLS.Name); d == zone.Name {
			continue // already on its zone certificate
		}
		trust := model.TrustPublic
		if c := st.Cert(r.Instance, r.TLS.Name); (c != nil && c.Kind == certs.Origin) || (r.DNS == model.DNSProxied && acct.caps().OriginCA) {
			trust = model.TrustOrigin
		}
		k := r.Instance + "|" + zone.Name + "|" + trust
		g := groups[k]
		if g == nil {
			g = &consolidateGroup{Instance: r.Instance, Zone: zone.Name, Trust: trust, Account: acct.label(), acct: acct, zone: zone}
			groups[k] = g
		}
		g.Routes = append(g.Routes, r.ID)
		g.hosts = union(g.hosts, r.Names())
	}
	for _, g := range groups {
		h := &certHome{ed: st.EdgeOf(g.Instance)}
		name := ""
		if d := st.Domain(g.Zone); d != nil {
			name = d.Certs.Of(g.Trust)
		}
		cur := st.Cert(g.Instance, name)
		want := zoneNames(g.Zone, g.hosts)
		switch {
		case cur != nil && coversAll(cur.Names, g.hosts):
			g.Cert, g.Action, g.Names = cur.Name, "use", cur.Names
		case cur != nil:
			g.Cert, g.Action, g.Names = cur.Name, "reissue", union(cur.Names, want)
		default:
			for _, c := range st.Certs {
				if c.Instance == g.Instance && trustOf(c.Kind) == g.Trust && coversAll(c.Names, append(append([]string{}, want...), g.hosts...)) {
					g.Cert, g.Action, g.Names = c.Name, "adopt", c.Names
					break
				}
			}
			if g.Action == "" {
				g.Cert, g.Action, g.Names = zoneCertName(g.Zone, g.Trust), "issue", want
			}
		}
		if g.Action == "issue" || g.Action == "reissue" {
			if why := canIssue(g.acct, h, g.Trust); why != "" {
				g.Action, g.Why = "blocked", why
				for _, id := range g.Routes {
					p.Kept = append(p.Kept, id+": "+why)
				}
				continue
			}
		}
		for _, id := range g.Routes {
			moved[id] = true
		}
		p.Groups = append(p.Groups, g)
	}
	sort.Slice(p.Groups, func(i, j int) bool {
		a, b := p.Groups[i], p.Groups[j]
		return a.Zone+a.Trust+a.Instance < b.Zone+b.Trust+b.Instance
	})
	targets := map[string]bool{}
	for _, g := range p.Groups {
		targets[g.Instance+"/"+g.Cert] = true
	}
	for _, c := range st.Certs {
		users := st.CertUsers(c.Instance, c.Name)
		if len(users) == 0 || targets[c.Instance+"/"+c.Name] {
			continue
		}
		left := 0
		for _, u := range users {
			if !moved[u] {
				left++
			}
		}
		if left == 0 {
			p.Unused = append(p.Unused, c.Instance+"/"+c.Name)
		}
	}
	sort.Strings(p.Kept)
	sort.Strings(p.Unused)
	return p
}

func printConsolidatePlan(p *consolidatePlan, removeOld bool) {
	ui.Heading("Consolidate certificates", "one certificate per zone (CERT-08)")
	if len(p.Groups) == 0 {
		ui.Info("nothing to move: every route is on its zone's certificate, or its zone cannot have one")
	}
	var t [][]string
	for _, g := range p.Groups {
		act := map[string]string{"use": ui.OK("exists"), "adopt": ui.OK("exists, becomes the zone's"), "issue": ui.Warn("new"), "reissue": ui.Warn("reissued with " + strings.Join(g.Names, ", "))}[g.Action]
		t = append(t, []string{ui.Bold(g.Zone), g.Trust, g.Cert + " " + ui.Muted("(") + act + ui.Muted(")"), strconv.Itoa(len(g.Routes)) + " " + either(len(g.Routes), "route", "routes")})
	}
	if len(t) > 0 {
		ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"ZONE", "TRUST", "CERTIFICATE", "ROUTES"}})
	}
	for _, g := range p.Groups {
		ui.Plain("    " + g.Cert + ui.Muted(" ← ") + strings.Join(g.Routes, ", "))
		if g.Action == "issue" {
			ui.Hint(g.Cert + " is issued for " + strings.Join(g.Names, ", ") + " on " + g.Instance + " through DNS account " + g.Account)
		}
	}
	if len(p.Kept) > 0 {
		ui.Plain("")
		ui.Plain("  " + ui.Bold("Keep their certificate"))
		for _, k := range p.Kept {
			ui.Plain("    " + ui.Muted(ui.SymRing) + " " + k)
		}
	}
	if len(p.Unused) > 0 {
		ui.Plain("")
		title := "Unused afterwards (kept — delete them with --remove-old)"
		if removeOld {
			title = "Unused afterwards (deleted with --remove-old)"
		}
		ui.Plain("  " + ui.Bold(title))
		for _, u := range p.Unused {
			ui.Plain("    " + ui.Muted(ui.SymRing) + " " + u)
		}
	}
}

func certConsolidateCmd(e *env) *cobra.Command {
	var zone string
	var dryRun, removeOld, asJSON bool
	c := &cobra.Command{
		Use:   "consolidate",
		Short: "move every route of a zone onto its zone certificate (one per zone), then list the per-host ones left unused",
		Long: "For each zone a DNS account sees: makes sure the zone has its certificate (reused, an existing one\n" +
			"covering the zone, or issued: Origin CA for routes on an Origin CA certificate or proxied, Let's Encrypt\n" +
			"DNS-01 otherwise), and re-points every route of the zone to it in one apply per instance. Per-host\n" +
			"certificates no route uses afterwards are listed; --remove-old deletes them (never one a route still\n" +
			"names). Zones without a DNS API (manual) keep their per-host certificates. --dry-run prints the plan.",
		Example:     "ngitool cert consolidate --dry-run\nngitool cert consolidate --zone example.com --yes\nngitool cert consolidate --remove-old --yes",
		Annotations: map[string]string{annSynopsis: "consolidate [--zone Z] [--dry-run] [--remove-old]"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if dryRun {
				e.dnsReadOnly = true
				defer func() { e.dnsReadOnly = false }()
			}
			if zone != "" {
				z, err := model.NormalizeHost(zone)
				if err != nil {
					return &UsageError{Msg: err.Error()}
				}
				zone = z
			}
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			var p *consolidatePlan
			run := func() { p = e.planConsolidate(ctx, st, zone) }
			if asJSON {
				run()
			} else {
				_ = ui.Task("Working out the zone of every route", func(*ui.TaskCtl) error { run(); return nil })
			}
			if asJSON && dryRun {
				return printJSON(p)
			}
			printConsolidatePlan(p, removeOld)
			if dryRun {
				ui.Plain("")
				ui.Info("dry run — nothing was changed")
				return nil
			}
			if len(p.Groups) == 0 {
				return nil
			}
			if ok, err := ui.Sure(e.yes, "Consolidate?", "certificates are issued first; each instance's routes move in one apply"); err != nil || !ok {
				if err == nil {
					err = errCancelled
				}
				return err
			}
			return e.consolidate(cmd, p, removeOld)
		},
	}
	c.Flags().StringVar(&zone, "zone", "", "only this zone")
	c.Flags().BoolVar(&dryRun, "dry-run", false, "print the plan, change nothing")
	c.Flags().BoolVar(&removeOld, "remove-old", false, "delete the per-host certificates left unused")
	c.Flags().BoolVar(&asJSON, "json", false, "with --dry-run: the plan as JSON")
	return c
}

func (e *env) consolidate(cmd *cobra.Command, p *consolidatePlan, removeOld bool) error {
	ctx := cmd.Context()
	rep := e.freshReport(ctx, true)
	byInst := map[string][]*consolidateGroup{}
	var insts []string
	for _, g := range p.Groups {
		if byInst[g.Instance] == nil {
			insts = append(insts, g.Instance)
		}
		byInst[g.Instance] = append(byInst[g.Instance], g)
	}
	sort.Strings(insts)
	// The user confirmed the plan: the per-certificate confirms are not asked again.
	prevYes := e.yes
	e.yes = true
	defer func() { e.yes = prevYes }()
	var failed []string
	for _, id := range insts {
		in := rep.Find(id)
		if in == nil {
			failed = append(failed, id+": not found by the scan")
			continue
		}
		st, err := model.Load(e.paths)
		if err != nil {
			return err
		}
		h, err := e.homeOf(ctx, st, in)
		if err != nil {
			failed = append(failed, id+": "+err.Error())
			continue
		}
		type done struct {
			g   *consolidateGroup
			res *zoneCertResult
		}
		var ready []done
		for _, g := range byInst[id] {
			res, why, err := e.zoneCert(ctx, st, h, g.acct, g.zone, g.Trust, g.hosts, false, false)
			if err == nil && res == nil {
				err = errors.New(why)
			}
			if err != nil {
				failed = append(failed, g.Zone+" ("+g.Trust+"): "+err.Error())
				continue
			}
			ready = append(ready, done{g, res})
		}
		if len(ready) == 0 {
			continue
		}
		var touched []string
		for _, r := range ready {
			touched = append(touched, r.g.Routes...)
		}
		_, err = e.change(ctx, rep, in, txFlags{}, "cert consolidate", touched, func(next *model.State) error {
			for _, r := range ready {
				recordZoneCert(next, r.res, r.g.acct, r.g.zone)
				for _, rid := range r.g.Routes {
					x := next.Route(rid)
					if x == nil || x.TLS == nil {
						continue
					}
					aop := x.TLS.AOP
					x.TLS = r.res.Cert.TLS()
					x.TLS.AOP = aop
				}
			}
			return validate(next, rep, touched, nil)
		})
		if err != nil {
			for _, r := range ready {
				if r.res.New {
					if rerr := e.removeCertFiles(ctx, h, *r.res.Cert); rerr != nil {
						ui.Warning("the new certificate's files stay: " + rerr.Error())
					}
				}
			}
			failed = append(failed, in.Name+": "+err.Error())
			continue
		}
	}
	if removeOld {
		e.removeUnused(ctx, rep, p.Unused)
	} else if len(p.Unused) > 0 {
		ui.Hint(strconv.Itoa(len(p.Unused)) + " per-host " + either(len(p.Unused), "certificate is", "certificates are") + " unused now — delete with: ngitool cert consolidate --remove-old, or ngitool cert rm <name>")
	}
	if len(failed) > 0 {
		return errors.New("not consolidated:\n" + strings.Join(failed, "\n"))
	}
	return nil
}

// removeUnused deletes certificates (instance/name) that no route names
// any more — checked again on the saved state, never trusting the plan.
func (e *env) removeUnused(ctx context.Context, rep *discover.Report, unused []string) {
	for _, u := range unused {
		cut := strings.LastIndex(u, "/")
		inst, name := u[:cut], u[cut+1:]
		st, err := model.Load(e.paths)
		if err != nil {
			ui.Warning(err.Error())
			return
		}
		c := st.Cert(inst, name)
		if c == nil {
			continue
		}
		if users := st.CertUsers(inst, name); len(users) > 0 {
			ui.Warning(name + " is still used by " + strings.Join(users, ", ") + " — kept")
			continue
		}
		if d, _ := st.ZoneCertOf(name); d != "" {
			continue
		}
		in := rep.Find(inst)
		if in == nil {
			ui.Warning(name + ": " + inst + " was not found by the scan — kept")
			continue
		}
		h, err := e.homeOf(ctx, st, in)
		if err == nil {
			err = e.removeCertFiles(ctx, h, *c)
		}
		if err != nil {
			ui.Warning(name + " kept: " + err.Error())
			continue
		}
		err = e.withLock(ctx, true, func() error {
			cur, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			if len(cur.CertUsers(inst, name)) > 0 {
				return errors.New("a route uses it again")
			}
			cur.RemoveCert(inst, name)
			return model.Save(e.paths, cur)
		})
		if err != nil {
			ui.Warning(name + ": " + err.Error())
			continue
		}
		ui.Done("deleted " + name + ui.Muted(" (unused per-host certificate)"))
	}
}
