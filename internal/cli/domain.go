package cli

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

func domainCmd(e *env) *cobra.Command {
	c := &cobra.Command{
		Use:   "domain",
		Short: "zones: the DNS account that owns each, and its zone certificates",
		Long: "add   record a zone: its DNS account (asked of every account, or --account) and, if asked, its zone certificate\n" +
			"edit  move a zone to another DNS account\n" +
			"ls    every domain with its account, zone certificates and apex\n" +
			"rm    remove a domain with its hosts (hosts of a more specific domain stay)",
		Annotations: map[string]string{annGroup: "certs", annSynopsis: "domain add|edit|ls|rm"},
		Args:        noArgs,
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(domainAddCmd(e), domainEditCmd(e), domainLsCmd(e))
	o := &rmOpts{}
	rm := &cobra.Command{
		Use: "rm [domain]", Short: "remove a domain with its hosts, paths and (asked) certificate and DNS", Args: maxArgs(1),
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
		if err := ui.Need("zone", "a zone argument (example.com)"); err != nil {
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
	var account, issue, instance string
	c := &cobra.Command{
		Use:   "add [zone]",
		Short: "record a zone with its DNS account, optionally issuing its zone certificate",
		Long: "Without --account every DNS account is asked which one sees the zone; two that do are asked about on a\n" +
			"terminal, and need --account off one (CERT-09). A manual account (no API) is named with --account.\n" +
			"--issue origin makes a Cloudflare Origin CA certificate for the zone and *.zone; --issue public a Let's\n" +
			"Encrypt one through DNS-01 (the edge stack's certbot). Routes of the zone then use it (CERT-06).",
		Example:     "ngitool domain add example.com\nngitool domain add example.com --account cf-main --issue origin --yes\nngitool domain add example.org --account registrar --issue none",
		Annotations: map[string]string{annSynopsis: "add <zone> [--account A] [--issue origin|public|none]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			zone, err := domainArg(args, "Zone")
			if err != nil {
				return err
			}
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			var acct *dnsAcct
			var z *model.Zone
			if account != "" {
				a := accountNamed(e.accounts(ctx, st, true), account)
				if a == nil {
					return &UsageError{Msg: "no DNS account " + account + " — see: ngitool dns account ls"}
				}
				if !a.caps().Records {
					acct, z = a, &model.Zone{Name: zone}
					e.rememberZone(ctx, st, *z, a)
				}
			}
			if z == nil {
				if acct, z, err = e.zoneOwner(ctx, st, zone, account); err != nil {
					return err
				}
				if acct == nil {
					return errNoAccount(zone)
				}
			}
			if z.Name != zone {
				return errors.New(zone + " lives in the zone " + z.Name + " (account " + acct.label() + ") — record that one: ngitool domain add " + z.Name)
			}
			if acct.implicit != "" {
				// An unsaved account has no name to record; the domain is kept anyway.
				err := e.withLock(ctx, true, func() error {
					cur, err := model.Load(e.paths)
					if err != nil {
						return err
					}
					if cur.Domain(zone) == nil {
						zz := *z
						cur.Domains = append(cur.Domains, model.Domain{Name: zone, Zone: &zz, Added: model.Now(time.Now())})
					}
					return model.Save(e.paths, cur)
				})
				if err != nil {
					return err
				}
				ui.Hint("the token comes from " + acct.implicit + ", which is not a saved account — save it to record the owner: ngitool dns account add")
			}
			ui.Done("domain " + ui.Bold(zone) + ui.Muted(" · DNS account "+acct.label()+" ("+acct.Kind+")"))
			if issue == "" {
				issue = "none"
				if ui.CanPrompt() {
					caps := acct.caps()
					opts := []ui.Option{
						{Value: model.TrustOrigin, Label: "Cloudflare Origin CA", Hint: zone + " + *." + zone + ", 15 years, for proxied hosts"},
						{Value: model.TrustPublic, Label: "Let's Encrypt (DNS-01)", Hint: zone + " + *." + zone + ", trusted by browsers, renews itself"},
						{Value: "none", Label: "Not now", Hint: "route add issues it when the first host needs it"},
					}
					if !caps.OriginCA {
						opts[0].Disabled = "needs a Cloudflare account"
					}
					if !caps.DNS01 {
						opts[1].Disabled = acct.label() + " has no DNS API — hosts get per-host HTTP-01 certificates"
					}
					if issue, err = ui.Select(ui.SelectOpts{Title: "Zone certificate", Options: opts, Default: "none"}); err != nil {
						return err
					}
				}
			}
			switch issue {
			case "none":
				return nil
			case model.TrustOrigin, model.TrustPublic:
			default:
				return &UsageError{Msg: "--issue is origin, public or none"}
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
			res, why, err := e.zoneCert(ctx, st, h, acct, z, issue, nil, false, false)
			if err != nil {
				return err
			}
			if res == nil {
				return errors.New("no " + issue + " zone certificate for " + zone + ": " + why)
			}
			if err := e.withLock(ctx, true, func() error {
				cur, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				recordZoneCert(cur, res, acct, z)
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
	c.Flags().StringVar(&account, "account", "", "the DNS account that owns the zone")
	c.Flags().StringVar(&issue, "issue", "", "zone certificate now: origin, public or none")
	c.Flags().StringVar(&instance, "instance", "", "instance the certificate is for (default: the front door)")
	return c
}

func domainEditCmd(e *env) *cobra.Command {
	var account string
	c := &cobra.Command{
		Use:         "edit [zone]",
		Short:       "move a zone to another DNS account",
		Long:        "The new account must see the zone (checked through its API) unless it is manual; --force skips the check.",
		Annotations: map[string]string{annSynopsis: "edit <zone> --account A"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			zone, err := domainArg(args, "Zone")
			if err != nil {
				return err
			}
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			if st.Domain(zone) == nil {
				return &UsageError{Msg: "no domain " + zone + " — add it: ngitool domain add " + zone}
			}
			if account == "" {
				if err := ui.Need("account", "--account NAME"); err != nil {
					return err
				}
				if account, err = e.pickAccount(st, nil, "DNS account for "+zone); err != nil {
					return err
				}
			}
			a := accountNamed(e.accounts(ctx, st, false), account)
			if a == nil {
				return &UsageError{Msg: "no DNS account " + account + " — see: ngitool dns account ls"}
			}
			var z *model.Zone
			if a.caps().Records && !e.force {
				p, err := a.provider()
				if err != nil {
					return err
				}
				if z, err = p.FindZone(ctx, zone); err != nil {
					return err
				}
				if z == nil || z.Name != zone {
					return errors.New("DNS account " + account + " does not see the zone " + zone + " — pass --force to record it anyway")
				}
			}
			return e.withLock(ctx, true, func() error {
				cur, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				d := cur.Domain(zone)
				if d == nil {
					return errors.New("domain " + zone + " is gone")
				}
				d.Account = account
				// The old zone ID belonged to the old account's provider:
				// without a fresh lookup (manual, --force) keep the name only,
				// and the next use asks the new account for the ID.
				if z == nil {
					z = &model.Zone{Name: zone}
				}
				d.Zone = z
				if err := model.Save(e.paths, cur); err != nil {
					return err
				}
				ui.Done("domain " + ui.Bold(zone) + " → DNS account " + account)
				return nil
			})
		},
	}
	c.Flags().StringVar(&account, "account", "", "the DNS account that owns the zone")
	return c
}

func domainLsCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use: "ls", Short: "every domain with its DNS account, zone certificates and apex", Args: noArgs,
		Annotations: map[string]string{annSynopsis: "ls [--json]"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(st.Domains)
			}
			ui.Heading("Domains", strconv.Itoa(len(st.Domains)))
			if len(st.Domains) == 0 {
				ui.Hint("none — ngitool domain add <zone>, or a route whose zone a DNS account sees")
				return nil
			}
			var t [][]string
			for _, d := range st.Domains {
				acct := ui.Warn("no account")
				if d.Account != "" {
					acct = d.Account
					if a := st.DNSAccount(d.Account); a != nil {
						acct += ui.Muted(" " + a.Kind)
					} else {
						acct = ui.Err(d.Account + " (gone)")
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
				t = append(t, []string{ui.Bold(d.Name), acct, cert("origin", d.Certs.Origin), cert("public", d.Certs.Public), apex})
			}
			ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"DOMAIN", "ACCOUNT", "ORIGIN CERT", "PUBLIC CERT", "APEX"}})
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}
