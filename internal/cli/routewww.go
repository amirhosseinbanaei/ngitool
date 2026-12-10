package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/discover"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// www.<host> (RP-01): route add and route edit ask it before the
// certificate, so a new certificate covers it too; route www changes it on
// its own — serve the site on both names, redirect www to <host>, or off.

// wizardWWW is the www step of route add/edit. It is asked for a whole-host
// route of a domain's own name (and on edit whenever www is on already);
// --www, --www-redirect and --no-www answer it, for any host.
func wizardWWW(cmd *cobra.Command, o *routeOpts, st *model.State, d *draft) error {
	r := &d.route
	fl := cmd.Flags()
	set := fl.Changed("www") || fl.Changed("www-redirect") || fl.Changed("no-www")
	if r.Path != "" {
		if set && (o.www || o.wwwRedirect) {
			return &UsageError{Msg: "www belongs to the whole host, not a path: ngitool route www " + r.Host}
		}
		r.SetWWW(model.WWWOff)
		return nil
	}
	switch {
	case set:
		mode, err := wwwFromFlags(o)
		if err != nil {
			return err
		}
		r.SetWWW(mode)
	case !ui.CanPrompt():
	case offerWWW(st, r.Host) || r.WWW:
		mode, err := askWWW(r.Host, r.WWWMode())
		if err != nil {
			return err
		}
		r.SetWWW(mode)
	}
	return nil
}

// wwwFromFlags is the mode --www, --www-redirect and --no-www ask for.
func wwwFromFlags(o *routeOpts) (string, error) {
	switch {
	case o.noWWW && (o.www || o.wwwRedirect):
		return "", &UsageError{Msg: "--no-www with --www or --www-redirect: pick one"}
	case o.wwwRedirect:
		return model.WWWToApex, nil
	case o.www:
		return model.WWWServe, nil
	}
	return model.WWWOff, nil
}

// offerWWW: the wizard asks about www.<host> for a domain's own name
// (example.com), not for its subdomains (api.example.com) or www itself.
func offerWWW(st *model.State, host string) bool {
	return !strings.HasPrefix(host, "www.") && zoneOf(st, host) == host
}

// askWWW asks what www.<host> does, the current mode preselected.
func askWWW(host, cur string) (string, error) {
	return ui.Select(ui.SelectOpts{Title: "www." + host, Note: "it needs its own DNS record, and the certificate must cover it (RP-01)",
		Default: cur, Options: []ui.Option{
			{Value: model.WWWOff, Label: "Not answered", Hint: "only " + host},
			{Value: model.WWWServe, Label: "Serve the site on both", Hint: host + " and www." + host},
			{Value: model.WWWToApex, Label: "Redirect www to " + host, Hint: "www." + host + " → 301 → " + host},
		}})
}

// wwwLabel says a mode in words.
func wwwLabel(host, mode string) string {
	switch mode {
	case model.WWWServe:
		return "www." + host + " serves the site"
	case model.WWWToApex:
		return "www." + host + " redirects to " + host
	}
	return "www." + host + " is not answered"
}

// tlsCovers reports whether the route's certificate covers names, reading
// its names from the candidates (the file on disk) when they are known
// there, else from the route. Unknown names count as covering.
func tlsCovers(cands []certCand, t *model.TLS, names []string) bool {
	ns := t.Names
	for _, c := range cands {
		if c.Cert == t.Cert && len(c.Names) > 0 {
			ns = c.Names
		}
	}
	return len(ns) == 0 || coversAll(ns, names)
}

// uncovered are the names the route's certificate does not cover.
func uncovered(cands []certCand, t *model.TLS, names []string) []string {
	var out []string
	for _, n := range names {
		if !tlsCovers(cands, t, []string{n}) {
			out = append(out, n)
		}
	}
	return out
}

func routeWWWCmd(e *env) *cobra.Command {
	o := &routeOpts{}
	c := &cobra.Command{
		Use:   "www [host] [serve|redirect|off]",
		Short: "www.<host> of a site: serve it there too, redirect it to <host>, or turn it off (RP-01)",
		Long: "Changes only what www.<host> does; the rest of the route stays. Left out, the host and the mode are asked.\n\n" +
			"  serve     the site on both <host> and www.<host>\n" +
			"  redirect  www.<host> answers 301 → <host> (https when the route has a certificate)\n" +
			"  off       www.<host> is not answered\n\n" +
			"serve and redirect need a certificate that covers www.<host> as well: one already on the instance,\n" +
			"or a new one with --issue (Let's Encrypt validates www.<host> too, so make its DNS record first).",
		Example: "ngitool route www example.com redirect --issue letsencrypt\n" +
			"ngitool route www example.com serve --cert example.com-zone-origin\n" +
			"ngitool route www example.com off",
		Annotations: map[string]string{annSynopsis: "www [host] [serve|redirect|off] [--issue KIND|--cert NAME]"},
		Args:        maxArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, mode := "", ""
			if len(args) > 0 {
				target = args[0]
			}
			if len(args) > 1 {
				mode = args[1]
			}
			return e.routeWWW(cmd, o, target, mode)
		},
	}
	fl := c.Flags()
	fl.StringVar(&o.cert, "cert", "", "a certificate already on the instance that covers www.<host> too, by name or path")
	fl.StringVar(&o.issue.kind, "issue", "", "issue a new certificate for <host> and www.<host>: letsencrypt, origin, custom or self-signed")
	fl.StringVar(&o.issue.challenge, "challenge", "", "--issue letsencrypt: http (HTTP-01, the only one)")
	fl.StringVar(&o.issue.certFile, "cert-file", "", "--issue origin|custom: the certificate (full chain) PEM")
	fl.StringVar(&o.issue.keyFile, "key-file", "", "--issue origin|custom: the private key PEM")
	fl.BoolVar(&o.issue.staging, "staging", false, "--issue letsencrypt: the staging CA")
	fl.BoolVar(&o.issue.force, "force-preflight", false, "--issue letsencrypt: ask Let's Encrypt although the HTTP-01 preflight failed")
	o.txFlags.add(c)
	return c
}

// routeWWW changes what www.<host> does on a host's route, with a
// certificate that covers it when it is answered.
func (e *env) routeWWW(cmd *cobra.Command, o *routeOpts, target, mode string) error {
	ctx := cmd.Context()
	st, err := model.Load(e.paths)
	if err != nil {
		return err
	}
	if target == "" {
		if err := ui.Need("host", "<host>"); err != nil {
			return err
		}
		if target, err = pickRoute(st, "Which site?"); err != nil {
			return err
		}
	}
	host, _, err := model.ParseTarget(target)
	if err != nil {
		return codeErr(err)
	}
	old := st.Route(host) // www belongs to the whole host's route
	if old == nil {
		if st.Route(target) != nil {
			return &UsageError{Msg: host + " has only path routes: www needs a route for the whole host (ngitool route add " + host + ")"}
		}
		return &UsageError{Msg: "no route " + host + " — see: ngitool route ls", Cmd: "ngitool route www"}
	}
	if mode == "" {
		if err := ui.Need("www mode", "serve, redirect or off"); err != nil {
			return err
		}
		if mode, err = askWWW(host, old.WWWMode()); err != nil {
			return err
		}
	} else if mode, err = model.ParseWWW(mode); err != nil {
		return &UsageError{Msg: err.Error(), Cmd: "ngitool route www"}
	}
	if mode == old.WWWMode() && o.cert == "" && o.issue.kind == "" {
		ui.Done(wwwLabel(host, mode) + ui.Muted(" already — nothing to change"))
		return nil
	}

	rep := e.freshReport(ctx, true)
	in, err := e.instanceFor(rep, st, old.Instance, true)
	if err != nil {
		return err
	}
	d := &draft{route: *old, oldID: old.ID, oldPool: old.Pool, reuse: true}
	if p := st.Pool(old.Pool); p != nil {
		d.pool = *p
	}
	d.route.SetWWW(mode)
	d.zoneName = zoneOf(st, host)
	d.dnsIP = serverIP(st, in)
	if dm := st.Domain(d.zoneName); dm != nil {
		d.dnsHost = dm.DNS
	}
	if d.route.TLS != nil || o.cert != "" || o.issue.kind != "" {
		if err := e.wwwCert(cmd, o, st, in, d); err != nil {
			return err
		}
	}
	printRoutePlan(d, in, true)
	if err := e.commitDraft(ctx, rep, in, o.txFlags, "route www "+d.route.ID+" "+mode, d, true); err != nil || o.dryRun {
		return err
	}
	// the certificate it used before may be left over now
	if t := old.TLS; t != nil && (d.route.TLS == nil || d.route.TLS.Cert != t.Cert) {
		if after, err := model.Load(e.paths); err == nil && after.Cert(in.ID, t.Name) != nil && !certInUse(after, t.Cert) {
			ui.Hint("certificate " + t.Name + " is unused now — remove it: ngitool cert rm " + t.Name)
		}
	}
	return nil
}

// certInUse: a route still serves the certificate file.
func certInUse(st *model.State, cert string) bool {
	for _, r := range st.Routes {
		if r.TLS != nil && r.TLS.Cert == cert {
			return true
		}
	}
	return false
}

// wwwCert keeps the route's certificate when it covers every name it now
// answers; otherwise --cert, --issue, a pick on a terminal, or the one
// certificate on the instance that covers them all.
func (e *env) wwwCert(cmd *cobra.Command, o *routeOpts, st *model.State, in *discover.Instance, d *draft) error {
	r := &d.route
	names := r.Names()
	cands := e.certCands(st, in)
	cover := covering(cands, names)
	switch {
	case o.issue.kind != "":
		return e.newCertForRoute(cmd, o, st, in, d)
	case o.cert != "":
		for i := range cands {
			if cands[i].Name == o.cert || cands[i].Cert == o.cert {
				if len(cands[i].Names) > 0 && len(covering(cands[i:i+1], names)) == 0 {
					return problemErr(model.Problem{Code: "RP-18", Msg: "certificate " + cands[i].Name + " does not cover " + strings.Join(names, ", "),
						Fix: "--issue letsencrypt (or origin, custom) makes one that does"})
				}
				r.TLS = &cands[i].TLS
				return nil
			}
		}
		return problemErr(model.Problem{Code: "RP-18", Msg: "no certificate " + o.cert + " on " + in.Name, Fix: "pick one of: " + certList(cands)})
	case r.TLS != nil && tlsCovers(cands, r.TLS, names):
		return nil
	case ui.CanPrompt():
		var opts []ui.Option
		for _, c := range cover {
			opts = append(opts, ui.Option{Value: c.Cert, Label: c.Name, Hint: certHint(c)})
		}
		opts = append(opts, ui.Option{Value: "\x00issue", Label: "Issue a new certificate…", Hint: "for " + strings.Join(names, " and ")})
		def := "\x00issue"
		if len(cover) > 0 {
			def = cover[0].Cert
		}
		v, err := ui.Select(ui.SelectOpts{Title: "Certificate", Note: r.TLS.Name + " does not cover " + strings.Join(uncovered(cands, r.TLS, names), ", "), Options: opts, Default: def})
		if err != nil {
			return err
		}
		if v == "\x00issue" {
			return e.newCertForRoute(cmd, o, st, in, d)
		}
		for i := range cover {
			if cover[i].Cert == v {
				r.TLS = &cover[i].TLS
			}
		}
		return nil
	case len(cover) == 1:
		r.TLS = &cover[0].TLS
		ui.Info("certificate " + r.TLS.Name + " covers " + strings.Join(names, ", "))
		return nil
	}
	return problemErr(model.Problem{Code: "RP-18", Msg: "certificate " + r.TLS.Name + " does not cover " + strings.Join(uncovered(cands, r.TLS, names), ", "),
		Fix: "ngitool route www " + r.Host + " " + r.WWWMode() + " --issue letsencrypt (or --cert NAME)"})
}
