package cli

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/dnshost"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

func domainCmd(e *env) *cobra.Command {
	c := &cobra.Command{
		Use:     "domain",
		Aliases: []string{"domains", "dns"},
		Short:   "domains: which DNS each is on, and its zone certificates",
		Long: "add   record a domain with the DNS it is on (detected from its NS records, or --dns-host) and, if asked,\n" +
			"      import its Cloudflare Origin CA certificate\n" +
			"edit  change the DNS a domain is on\n" +
			"ls    every domain with its DNS host (recorded and detected), zone certificates and apex\n" +
			"rm    remove a domain with its hosts (hosts of a more specific domain stay)\n\n" +
			"NgiTool keeps no DNS credentials and never changes a DNS record: you make the records at your DNS host.\n" +
			"The DNS host only decides the certificate — behind Cloudflare's proxy an Origin CA certificate is enough.",
		Annotations: map[string]string{annGroup: "certs", annSynopsis: "domain add|edit|ls|rm"},
		Args:        noArgs,
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(domainAddCmd(e), domainEditCmd(e), domainLsCmd(e))
	o := &rmOpts{}
	rm := &cobra.Command{
		Use: "rm [domain]", Short: "remove a domain with its hosts, paths and (asked) certificate", Args: maxArgs(1),
		Annotations: map[string]string{annSynopsis: "rm <domain> [--purge]"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.kind = model.RmDomain
			return e.removeCmd(cmd, o, args)
		},
	}
	o.add(rm)
	c.AddCommand(rm)
	return c
}

func domainArg(args []string, what string) (string, error) {
	if len(args) == 0 {
		if err := ui.Need("domain", "a domain argument (example.com)"); err != nil {
			return "", err
		}
		v, err := ui.Input(ui.InputOpts{Title: what, Placeholder: "example.com", Validate: func(v string) error {
			_, err := model.NormalizeHost(v)
			return err
		}})
		if err != nil {
			return "", err
		}
		args = []string{v}
	}
	z, err := model.NormalizeHost(args[0])
	if err != nil {
		return "", &UsageError{Msg: err.Error()}
	}
	return z, nil
}

func domainAddCmd(e *env) *cobra.Command {
	var dnsHost, issue, instance, certFile, keyFile string
	c := &cobra.Command{
		Use:   "add [domain]",
		Short: "record a domain with the DNS it is on, optionally importing its Origin CA certificate",
		Long: "The DNS host is --dns-host, else asked on a terminal with the one its NS records name preselected, else\n" +
			"the detected one. Nothing is logged in to: NgiTool only reads public NS records.\n" +
			"--issue origin imports a Cloudflare Origin CA certificate for the domain and *.domain: you create it in\n" +
			"Cloudflare's dashboard (SSL/TLS → Origin Server) and paste it, or pass --cert-file and --key-file. Every\n" +
			"host of the domain then uses it (CERT-06).",
		Example: "ngitool domain add example.com\n" +
			"ngitool domain add example.com --dns-host cloudflare --issue origin\n" +
			"ngitool domain add example.com --issue origin --cert-file origin.pem --key-file origin.key --yes\n" +
			"ngitool domain add example.org --dns-host hetzner",
		Annotations: map[string]string{annSynopsis: "add <domain> [--dns-host H] [--issue origin|none]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			zone, err := domainArg(args, "Domain")
			if err != nil {
				return err
			}
			switch issue {
			case "", "none", model.TrustOrigin:
			case model.TrustPublic:
				return &UsageError{Msg: "--issue public is gone: a Let's Encrypt wildcard needs DNS-01 and so DNS credentials, which NgiTool no longer keeps — hosts get per-host HTTP-01 certificates, or import one: ngitool cert add " + zone + " --wildcard --kind custom"}
			default:
				return &UsageError{Msg: "--issue is origin or none"}
			}
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			host, err := e.dnsHostOf(ctx, st, zone, dnsHost)
			if err != nil {
				return err
			}
			if err := e.withLock(ctx, true, func() error {
				cur, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				recordDomain(cur, zone, host, "")
				return model.Save(e.paths, cur)
			}); err != nil {
				return err
			}
			ui.Done("domain " + ui.Bold(zone) + ui.Muted(" · DNS "+firstNonEmpty(dnshost.Label(host), "not known")))
			if issue == "" {
				issue = "none"
				switch {
				case certFile != "" || keyFile != "":
					issue = model.TrustOrigin
				case ui.CanPrompt() && host == dnshost.Cloudflare:
					opts := []ui.Option{
						{Value: model.TrustOrigin, Label: "Import its Cloudflare Origin CA certificate", Hint: zone + " + *." + zone + ", 15 years, for proxied hosts — made in Cloudflare's dashboard"},
						{Value: "none", Label: "Not now", Hint: "route add offers it when the first proxied host needs it"},
					}
					if issue, err = ui.Select(ui.SelectOpts{Title: "Zone certificate", Options: opts, Default: model.TrustOrigin}); err != nil {
						return err
					}
				}
			}
			switch issue {
			case "none":
				if host != dnshost.Cloudflare {
					ui.Hint("hosts of " + zone + " get per-host Let's Encrypt certificates (HTTP-01) when you add their routes")
				}
				return nil
			case model.TrustOrigin:
				if host != "" && host != dnshost.Cloudflare {
					ui.Warning(zone + " is on " + dnshost.Label(host) + ": an Origin CA certificate only works behind Cloudflare's proxy (CERT-03)")
				}
			}
			rep := e.freshReport(ctx, true)
			in, err := e.instanceFor(rep, st, instance, true)
			if err != nil {
				return err
			}
			h, err := e.homeOf(ctx, st, in)
			if err != nil {
				return err
			}
			st, _ = model.Load(e.paths)
			var res *zoneCertResult
			if certFile != "" || keyFile != "" {
				name := h.freeCertName(st, zoneCertName(zone, model.TrustOrigin))
				if d := st.Domain(zone); d != nil && d.Certs.Origin != "" {
					return errors.New(zone + " already has the Origin CA certificate " + d.Certs.Origin + " — remove it first: ngitool cert rm " + d.Certs.Origin)
				}
				c, err := e.issue(ctx, st, h, issueReq{Kind: certs.Origin, Name: name, Names: []string{zone, "*." + zone}, CertFile: certFile, KeyFile: keyFile})
				if err != nil {
					return err
				}
				res = &zoneCertResult{Cert: c, Zone: zone, Trust: model.TrustOrigin, New: true}
			} else {
				var why string
				if res, why, err = e.zoneCert(ctx, st, h, zone, model.TrustOrigin, nil, false, false); err != nil {
					return err
				}
				if res == nil {
					return errors.New("no Origin CA certificate for " + zone + ": " + why)
				}
			}
			if !coversAll(res.Cert.Names, []string{zone, "*." + zone}) {
				ui.Warning(res.Cert.Name + " covers " + strings.Join(res.Cert.Names, ", ") + " — not every host of " + zone)
			}
			if err := e.withLock(ctx, true, func() error {
				cur, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				recordZoneCert(cur, res, dnshost.Cloudflare)
				if d := cur.Domain(zone); d != nil && d.Instance == "" {
					d.Instance = in.ID
				}
				return model.Save(e.paths, cur)
			}); err != nil {
				return err
			}
			ui.Done("zone certificate " + ui.Bold(res.Cert.Name) + ui.Muted(" ("+strings.Join(res.Cert.Names, ", ")+")"))
			ui.Hint("routes of " + zone + " use it: ngitool route add app." + zone + " · existing ones: ngitool cert consolidate --zone " + zone)
			return nil
		},
	}
	c.Flags().StringVar(&dnsHost, "dns-host", "", "the DNS the domain is on: "+strings.Join(dnshost.Keys(), ", ")+" (default: detected)")
	c.Flags().StringVar(&issue, "issue", "", "zone certificate now: origin (import a Cloudflare Origin CA certificate) or none")
	c.Flags().StringVar(&certFile, "cert-file", "", "--issue origin: the Origin Certificate PEM saved from Cloudflare")
	c.Flags().StringVar(&keyFile, "key-file", "", "--issue origin: its private key PEM")
	c.Flags().StringVar(&instance, "instance", "", "instance the certificate is for (default: the front door)")
	var account string
	c.Flags().StringVar(&account, "account", "", "")
	_ = c.Flags().MarkDeprecated("account", "NgiTool keeps no DNS accounts any more: use --dns-host")
	return c
}

func domainEditCmd(e *env) *cobra.Command {
	var dnsHost string
	c := &cobra.Command{
		Use:         "edit [domain]",
		Short:       "change the DNS a domain is on",
		Long:        "Without --dns-host it is asked on a terminal, the host its NS records name preselected.",
		Example:     "ngitool domain edit example.com --dns-host cloudflare",
		Annotations: map[string]string{annSynopsis: "edit <domain> --dns-host H"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			zone, err := domainArg(args, "Domain")
			if err != nil {
				return err
			}
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			d := st.Domain(zone)
			if d == nil {
				return &UsageError{Msg: "no domain " + zone + " — add it: ngitool domain add " + zone}
			}
			if err := dnsHostFlag(dnsHost); err != nil {
				return err
			}
			if dnsHost == "" {
				if err := ui.Need("DNS host", "--dns-host "+strings.Join(dnshost.Keys(), "|")); err != nil {
					return err
				}
				if dnsHost, err = askDNSHost(zone, dnshost.Detect(ctx, zone), d.DNS); err != nil {
					return err
				}
			}
			if dnsHost != dnshost.Cloudflare {
				if c := d.Certs.Origin; c != "" {
					ui.Warning(zone + " has the Origin CA certificate " + c + ": off Cloudflare's proxy browsers reject it — routes need another one (ngitool route edit)")
				}
			}
			return e.withLock(ctx, true, func() error {
				cur, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				x := cur.Domain(zone)
				if x == nil {
					return errors.New("domain " + zone + " is gone")
				}
				x.DNS = dnsHost
				if err := model.Save(e.paths, cur); err != nil {
					return err
				}
				ui.Done("domain " + ui.Bold(zone) + " → DNS " + dnshost.Label(dnsHost))
				return nil
			})
		},
	}
	c.Flags().StringVar(&dnsHost, "dns-host", "", "the DNS the domain is on: "+strings.Join(dnshost.Keys(), ", "))
	return c
}

// domainRow is one domain with what its NS records say now.
type domainRow struct {
	model.Domain
	Detected dnshost.Result `json:"detected"`
}

// detectAll looks up every domain's NS records at once.
func detectAll(ctx context.Context, ds []model.Domain) []dnshost.Result {
	out := make([]dnshost.Result, len(ds))
	var wg sync.WaitGroup
	for i, d := range ds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = dnshost.Detect(ctx, d.Name)
		}()
	}
	wg.Wait()
	return out
}

// dnsCell is a domain's DNS host for a table: the recorded one, flagged
// when its NS records now name another (or none).
func dnsCell(recorded string, res dnshost.Result) string {
	switch {
	case res.Err != "" && recorded == "":
		return ui.Warn("unknown")
	case res.Err != "":
		return dnshost.Label(recorded) + ui.Muted(" (lookup: "+res.Err+")")
	case recorded == "":
		return ui.Warn(dnshost.Label(res.Host)) + ui.Muted(" (detected, not recorded)")
	case recorded != res.Host && recorded != dnshost.Other:
		return ui.Warn(dnshost.Label(recorded)) + ui.Muted(" — NS now say "+dnshost.Label(res.Host))
	}
	return dnshost.Label(recorded)
}

func domainLsCmd(e *env) *cobra.Command {
	var asJSON, noLookup bool
	c := &cobra.Command{
		Use: "ls", Short: "every domain with its DNS host (recorded and detected), zone certificates and apex", Args: noArgs,
		Annotations: map[string]string{annSynopsis: "ls [--json] [--no-lookup]"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			var found []dnshost.Result
			if !noLookup {
				found = detectAll(cmd.Context(), st.Domains)
			}
			if asJSON {
				rows := make([]domainRow, 0, len(st.Domains))
				for i, d := range st.Domains {
					r := domainRow{Domain: d}
					if found != nil {
						r.Detected = found[i]
					}
					rows = append(rows, r)
				}
				return printJSON(rows)
			}
			ui.Heading("Domains", strconv.Itoa(len(st.Domains)))
			if len(st.Domains) == 0 {
				ui.Hint("none — ngitool domain add <domain>, or add a route: its domain is recorded with the DNS it is on")
				return nil
			}
			var t [][]string
			for i, d := range st.Domains {
				dns := firstNonEmpty(dnshost.Label(d.DNS), ui.Warn("not recorded"))
				ns := ui.Muted("–")
				if found != nil {
					dns = dnsCell(d.DNS, found[i])
					if len(found[i].NS) > 0 {
						ns = ui.Muted(strings.Join(found[i].NS, ", "))
					}
				}
				cert := func(label, name string) string {
					if name == "" {
						return ui.Muted(label + " –")
					}
					return label + " " + name
				}
				apex := ui.Muted("apex not served")
				if r := st.Route(d.Name); r != nil {
					apex = model.Describe(st.Pool(r.Pool))
				}
				t = append(t, []string{ui.Bold(d.Name), dns, ns, cert("origin", d.Certs.Origin), cert("public", d.Certs.Public), apex})
			}
			ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"DOMAIN", "DNS", "NAME SERVERS", "ORIGIN CERT", "PUBLIC CERT", "APEX"}})
			ui.Hint("NgiTool does not change DNS — make each host's A record at the DNS host shown")
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	c.Flags().BoolVar(&noLookup, "no-lookup", false, "do not look up NS records")
	return c
}
