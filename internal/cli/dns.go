package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/dns"
	"github.com/amirhosseinbanaei/NgiTool/internal/edge"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

func dnsCmd(e *env) *cobra.Command {
	c := &cobra.Command{
		Use:   "dns",
		Short: "DNS accounts of every provider: Cloudflare, DigitalOcean, Hetzner, manual",
		Long: "providers  the kinds NgiTool can drive and what each can do\n" +
			"account    add, ls, show, verify, edit, rm named accounts (two Cloudflare accounts side by side is fine)\n" +
			"zones      the zones each account can see",
		Annotations: map[string]string{annGroup: "certs", annSynopsis: "dns providers|account|zones"},
		Args:        noArgs,
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	acct := &cobra.Command{
		Use:         "account",
		Short:       "named DNS accounts: add, ls, show, verify, edit, rm",
		Annotations: map[string]string{annSynopsis: "account add|ls|show|verify|edit|rm"},
		Args:        noArgs,
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	acct.AddCommand(dnsAccountAddCmd(e), dnsAccountLsCmd(e), dnsAccountShowCmd(e), dnsAccountVerifyCmd(e), dnsAccountEditCmd(e), dnsAccountRmCmd(e))
	c.AddCommand(dnsProvidersCmd(e), acct, dnsZonesCmd(e), dnsAcmeHookCmd(e))
	return c
}

func capsText(c dns.Caps) string {
	var on []string
	for _, x := range []struct {
		ok   bool
		name string
	}{{c.Records, "records"}, {c.Proxy, "proxy"}, {c.OriginCA, "Origin CA"}, {c.DNS01, "DNS-01"}} {
		if x.ok {
			on = append(on, x.name)
		}
	}
	if len(on) == 0 {
		return "nothing automatic (records are printed for you)"
	}
	return strings.Join(on, ", ")
}

// ── providers ───────────────────────────────────────────────────────────────

func dnsProvidersCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:         "providers",
		Short:       "the provider kinds and what each can do",
		Annotations: map[string]string{annSynopsis: "providers [--json]"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			type row struct {
				Kind    string   `json:"kind"`
				Label   string   `json:"label"`
				Caps    dns.Caps `json:"caps"`
				Secrets []string `json:"secrets"`
				Scopes  string   `json:"scopes"`
			}
			var rows []row
			for _, k := range dns.Kinds() {
				r := row{Kind: k.Name, Label: k.Label, Caps: k.Caps, Secrets: []string{}, Scopes: k.Scopes}
				for _, f := range k.Secrets {
					r.Secrets = append(r.Secrets, f.Label)
				}
				rows = append(rows, r)
			}
			if asJSON {
				return printJSON(rows)
			}
			ui.Heading("DNS providers", strconv.Itoa(len(rows))+" kinds")
			var t [][]string
			for _, r := range rows {
				t = append(t, []string{ui.Bold(r.Kind), r.Label, capsText(r.Caps)})
			}
			ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"KIND", "PROVIDER", "CAN DO"}})
			for _, r := range rows {
				ui.Hint(r.Kind + ": " + r.Scopes)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

// ── account add ─────────────────────────────────────────────────────────────

type acctOpts struct {
	kind, name, label, tokenFile, proxied, rename, fromEdge string
}

// readToken is --token-file's token (a bare token, or a certbot ini line),
// else $CLOUDFLARE_API_TOKEN for a cloudflare account, else "".
func readTokenFlag(file, kind string) (string, error) {
	if file != "" {
		b, err := readTokenFile(file)
		if err != nil {
			return "", err
		}
		t := strings.TrimSpace(string(b))
		if m := regexp.MustCompile(`dns_cloudflare_api_token\s*=\s*(\S+)`).FindStringSubmatch(t); m != nil {
			t = m[1]
		}
		if t == "" || strings.ContainsAny(t, " \t\n") {
			return "", &UsageError{Msg: "--token-file " + file + ": expected one token"}
		}
		return t, nil
	}
	if kind == "cloudflare" {
		return os.Getenv("CLOUDFLARE_API_TOKEN"), nil
	}
	return "", nil
}

func parseOnOff(flag, v string) (bool, error) {
	switch v {
	case "on", "true", "yes":
		return true, nil
	case "off", "false", "no":
		return false, nil
	}
	return false, &UsageError{Msg: flag + " is on or off"}
}

func dnsAccountAddCmd(e *env) *cobra.Command {
	o := &acctOpts{}
	c := &cobra.Command{
		Use:   "add",
		Short: "add a DNS account: kind, name, token (verified before it is kept)",
		Long: "The token is asked with a masked input (off a terminal: --token-file, or $CLOUDFLARE_API_TOKEN for\n" +
			"cloudflare), verified with the provider, and written to /etc/ngitool/dns/<name>.json (0600 in a 0700\n" +
			"directory). It is never printed and never stored in state.json. --from-edge DIR adopts an edge stack's\n" +
			"secrets/cloudflare.ini in place instead (EDGE-06).",
		Example: "ngitool dns account add --kind cloudflare --name cf-main --token-file ~/cf.token\n" +
			"ngitool dns account add --kind digitalocean --name do --token-file ~/do.token\n" +
			"ngitool dns account add --kind manual --name registrar\n" +
			"ngitool dns account add --from-edge /opt/ngitool/edge --yes",
		Annotations: map[string]string{annSynopsis: "add [--kind K] [--name N] [--label L] [--token-file F]"},
		Args:        noArgs,
		RunE:        func(cmd *cobra.Command, _ []string) error { return e.dnsAccountAdd(cmd, o) },
	}
	fl := c.Flags()
	fl.StringVar(&o.kind, "kind", "", "cloudflare, digitalocean, hetzner or manual (see: ngitool dns providers)")
	fl.StringVar(&o.name, "name", "", "account name: lowercase letters, digits, '-' (default: the kind)")
	fl.StringVar(&o.label, "label", "", "a note shown next to the name")
	fl.StringVar(&o.tokenFile, "token-file", "", "file holding the API token")
	fl.StringVar(&o.proxied, "default-proxied", "", "cloudflare: new records proxied by default, on (default) or off")
	fl.StringVar(&o.fromEdge, "from-edge", "", "adopt this edge stack's secrets/cloudflare.ini as the account, in place")
	return c
}

func (e *env) dnsAccountAdd(cmd *cobra.Command, o *acctOpts) error {
	ctx := cmd.Context()
	st, err := model.Load(e.paths)
	if err != nil {
		return err
	}
	if o.fromEdge != "" {
		dir, _ := filepath.Abs(o.fromEdge)
		ini := edge.Layout{Dir: dir}.Token()
		if edge.ReadToken(dir) == "" {
			return errors.New(ini + " holds no token")
		}
		for _, a := range st.DNSAccounts {
			if a.Secret == ini {
				ui.Done("already DNS account " + ui.Bold(a.Name))
				return nil
			}
		}
		if err := dnsVerify(ctx, "cloudflare", edge.ReadToken(dir)); err != nil {
			return err
		}
		return e.saveAccount(ctx, model.DNSAccount{Name: firstNonEmpty(o.name, freeAccountName(st, "cloudflare")), Kind: "cloudflare",
			Label: firstNonEmpty(o.label, "edge stack "+dir), Secret: ini, DefaultProxied: true}, "")
	}
	kind := o.kind
	if kind == "" {
		if err := ui.Need("provider kind", "--kind cloudflare|digitalocean|hetzner|manual"); err != nil {
			return err
		}
		var opts []ui.Option
		for _, k := range dns.Kinds() {
			opts = append(opts, ui.Option{Value: k.Name, Label: k.Label, Hint: capsText(k.Caps)})
		}
		if kind, err = ui.Select(ui.SelectOpts{Title: "DNS provider", Options: opts}); err != nil {
			return err
		}
	}
	k, err := dns.KindOf(kind)
	if err != nil {
		return &UsageError{Msg: err.Error()}
	}
	name := o.name
	if name == "" {
		name = freeAccountName(st, kind)
		if ui.CanPrompt() {
			if name, err = ui.Input(ui.InputOpts{Title: "Account name", Default: name, Placeholder: name,
				Note: "how NgiTool refers to it: cf-main, cf-client, do …", Validate: func(v string) error {
					if v == "" {
						return nil
					}
					if st.DNSAccount(v) != nil {
						return errors.New("taken")
					}
					return checkAccountName(v)
				}}); err != nil {
				return err
			}
		}
	}
	if err := checkAccountName(name); err != nil {
		return &UsageError{Msg: err.Error()}
	}
	if st.DNSAccount(name) != nil {
		return &UsageError{Msg: "DNS account " + name + " exists — see: ngitool dns account show " + name}
	}
	proxied := kind == "cloudflare"
	if o.proxied != "" {
		if !k.Caps.Proxy {
			return &UsageError{Msg: "--default-proxied is for cloudflare accounts"}
		}
		if proxied, err = parseOnOff("--default-proxied", o.proxied); err != nil {
			return err
		}
	}
	token := ""
	if len(k.Secrets) > 0 {
		if token, err = readTokenFlag(o.tokenFile, kind); err != nil {
			return err
		}
		if token == "" {
			if err := ui.Need(k.Secrets[0].Label, "--token-file FILE"); err != nil {
				return err
			}
			for {
				if token, err = ui.Input(ui.InputOpts{Title: k.Secrets[0].Label, Secret: true, Note: k.Scopes}); err != nil {
					return err
				}
				if token == "" {
					return errCancelled
				}
				if err := dnsVerify(ctx, kind, token); err != nil {
					ui.Fail(err.Error())
					continue
				}
				break
			}
		} else if err := dnsVerify(ctx, kind, token); err != nil {
			return err
		}
	}
	a := model.DNSAccount{Name: name, Kind: kind, Label: o.label, DefaultProxied: proxied}
	if kind != "manual" {
		a.Secret = e.secretPath(name)
	}
	return e.saveAccount(ctx, a, token)
}

func dnsVerify(ctx context.Context, kind, token string) error {
	p, err := dns.New(kind, dns.Secret{Kind: kind, Token: token})
	if err != nil {
		return err
	}
	return ui.Task("Verifying the "+kind+" token", func(*ui.TaskCtl) error { return p.Verify(ctx) })
}

// saveAccount writes the secret (when token is set) and the account.
func (e *env) saveAccount(ctx context.Context, a model.DNSAccount, token string) error {
	a.Added = model.Now(time.Now())
	return e.withLock(ctx, true, func() error {
		st, err := model.Load(e.paths)
		if err != nil {
			return err
		}
		if st.DNSAccount(a.Name) != nil {
			return &UsageError{Msg: "DNS account " + a.Name + " exists"}
		}
		if token != "" {
			if err := dns.WriteSecret(a.Secret, dns.Secret{Kind: a.Kind, Token: token}); err != nil {
				return err
			}
		}
		st.DNSAccounts = append(st.DNSAccounts, a)
		if err := model.Save(e.paths, st); err != nil {
			return err
		}
		where := ""
		if a.Secret != "" {
			where = ", token in " + a.Secret
		}
		ui.Done("DNS account " + ui.Bold(a.Name) + ui.Muted(" ("+a.Kind+where+")"))
		ui.Hint("its zones: ngitool dns zones --account " + a.Name)
		return nil
	})
}

// ── account ls / show ───────────────────────────────────────────────────────

type acctRow struct {
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Label          string   `json:"label,omitempty"`
	Secret         string   `json:"secret,omitempty"` // the file's path, never its content
	DefaultProxied bool     `json:"defaultProxied"`
	Caps           dns.Caps `json:"caps"`
	Domains        []string `json:"domains"`
	Saved          bool     `json:"saved"`
	Added          string   `json:"added,omitempty"`
}

func acctRows(st *model.State, accts []*dnsAcct) []acctRow {
	var out []acctRow
	for _, a := range accts {
		r := acctRow{Name: a.Name, Kind: a.Kind, Label: a.Label, Secret: a.Secret, DefaultProxied: a.DefaultProxied, Caps: a.caps(), Domains: []string{}, Saved: a.implicit == "", Added: a.Added}
		if a.implicit != "" {
			r.Name, r.Secret = "", a.implicit
		} else if ds := st.DomainsOf(a.Name); ds != nil {
			r.Domains = ds
		}
		out = append(out, r)
	}
	return out
}

func dnsAccountLsCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:         "ls",
		Short:       "every DNS account with its kind and domains",
		Annotations: map[string]string{annSynopsis: "ls [--json]"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			rows := acctRows(st, e.accounts(cmd.Context(), st, !asJSON))
			if asJSON {
				if rows == nil {
					rows = []acctRow{}
				}
				return printJSON(rows)
			}
			ui.Heading("DNS accounts", strconv.Itoa(len(rows)))
			if len(rows) == 0 {
				ui.Hint("none yet — ngitool dns account add")
				return nil
			}
			var t [][]string
			for _, r := range rows {
				name := ui.Bold(r.Name)
				if !r.Saved {
					name = ui.Muted("(not saved)")
				}
				doms := strconv.Itoa(len(r.Domains)) + " " + either(len(r.Domains), "domain", "domains")
				if len(r.Domains) > 0 {
					doms += ": " + strings.Join(r.Domains[:min(3, len(r.Domains))], ", ")
				}
				t = append(t, []string{name, r.Kind, ui.Muted(firstNonEmpty(r.Label, "–")), doms, ui.Muted(firstNonEmpty(r.Secret, "no token"))})
			}
			ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"NAME", "KIND", "LABEL", "DOMAINS", "TOKEN FROM"}})
			for _, r := range rows {
				if !r.Saved {
					ui.Hint("keep " + r.Secret + " as a named account: ngitool dns account add --from-edge <dir>, or --kind cloudflare --token-file F (EDGE-06)")
					break
				}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func (e *env) pickAccount(st *model.State, args []string, title string) (string, error) {
	if len(args) == 1 {
		if st.DNSAccount(args[0]) == nil {
			return "", &UsageError{Msg: "no DNS account " + args[0] + " — see: ngitool dns account ls"}
		}
		return args[0], nil
	}
	if err := ui.Need("account", "an account name"); err != nil {
		return "", err
	}
	if len(st.DNSAccounts) == 0 {
		return "", errors.New("no DNS accounts yet — ngitool dns account add")
	}
	var opts []ui.Option
	for _, a := range st.DNSAccounts {
		opts = append(opts, ui.Option{Value: a.Name, Label: a.Name, Hint: a.Kind + " · " + strconv.Itoa(len(st.DomainsOf(a.Name))) + " domains"})
	}
	return ui.Select(ui.SelectOpts{Title: title, Options: opts})
}

func dnsAccountShowCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:         "show [name]",
		Short:       "one account: kind, label, token file, capabilities, domains",
		Annotations: map[string]string{annSynopsis: "show <name> [--json]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			name, err := e.pickAccount(st, args, "Which account?")
			if err != nil {
				return err
			}
			x := &dnsAcct{DNSAccount: *st.DNSAccount(name)}
			r := acctRows(st, []*dnsAcct{x})[0]
			if asJSON {
				return printJSON(r)
			}
			pairs := [][2]string{{"Kind", r.Kind}, {"Label", firstNonEmpty(r.Label, "–")}, {"Token file", firstNonEmpty(r.Secret, "none (manual)")},
				{"Can do", capsText(r.Caps)}, {"Domains", firstNonEmpty(strings.Join(r.Domains, ", "), "none yet")}}
			if r.Caps.Proxy {
				pairs = append(pairs, [2]string{"New records", map[bool]string{true: "proxied", false: "DNS only"}[r.DefaultProxied]})
			}
			ui.Plan("DNS account "+name, pairs)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

// ── account verify ──────────────────────────────────────────────────────────

type verifyRow struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

// verifyAccount checks the token and the scopes its capabilities need.
func verifyAccount(ctx context.Context, a *dnsAcct) verifyRow {
	r := verifyRow{Name: a.label(), Kind: a.Kind}
	p, err := a.provider()
	if err == nil {
		err = p.Verify(ctx)
	}
	if err != nil {
		r.Error = err.Error()
		return r
	}
	if sc, ok := p.(dns.ScopeChecker); ok {
		r.Missing = sc.MissingScopes(ctx)
	}
	r.OK = true
	return r
}

func dnsAccountVerifyCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:         "verify [name]",
		Short:       "check each token (or one) with its provider, and the scopes it lacks",
		Annotations: map[string]string{annSynopsis: "verify [name] [--json]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			accts := e.accounts(ctx, st, false)
			if len(args) == 1 {
				a := accountNamed(accts, args[0])
				if a == nil {
					return &UsageError{Msg: "no DNS account " + args[0] + " — see: ngitool dns account ls"}
				}
				accts = []*dnsAcct{a}
			}
			var rows []verifyRow
			run := func() {
				for _, a := range accts {
					rows = append(rows, verifyAccount(ctx, a))
				}
			}
			if asJSON {
				run()
			} else {
				_ = ui.Task("Verifying "+strconv.Itoa(len(accts))+" DNS "+either(len(accts), "account", "accounts"), func(*ui.TaskCtl) error { run(); return nil })
			}
			failed := 0
			for _, r := range rows {
				if !r.OK {
					failed++
				}
			}
			if asJSON {
				if rows == nil {
					rows = []verifyRow{}
				}
				if err := printJSON(rows); err != nil {
					return err
				}
			} else {
				for _, r := range rows {
					switch {
					case !r.OK:
						ui.Plain("  " + ui.Err(ui.SymErr) + " " + ui.Bold(r.Name) + " " + ui.Muted(r.Kind) + "  " + r.Error)
					case len(r.Missing) > 0:
						ui.Plain("  " + ui.Warn(ui.SymWarn) + " " + ui.Bold(r.Name) + " " + ui.Muted(r.Kind) + "  token ok · lacks: " + strings.Join(r.Missing, "; "))
					default:
						ui.Plain("  " + ui.OK(ui.SymOK) + " " + ui.Bold(r.Name) + " " + ui.Muted(r.Kind) + "  token ok")
					}
				}
			}
			if failed > 0 {
				return &ExitError{Code: ExitFail}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

// ── account edit ────────────────────────────────────────────────────────────

// stackCopies are the per-account credential files written into edge
// stacks for certbot (secrets/dns/<name>.ini|json): renewal configs name
// them, so they follow a rotated token and pin the name.
func stackCopies(st *model.State, name string) []string {
	var out []string
	for _, ed := range st.Edges {
		for _, ext := range []string{".ini", ".json"} {
			p := filepath.Join(edge.Layout{Dir: ed.Dir}.Secrets(), "dns", name+ext)
			if _, err := os.Lstat(p); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// writeStackCopy writes an account's token where certbot in an edge
// stack reads it: secrets/dns/<name>.ini (cloudflare plugin) or .json
// (the ngitool acme-hook). Returns the path.
func writeStackCopy(dir string, a model.DNSAccount, token string) (string, error) {
	base := filepath.Join(edge.Layout{Dir: dir}.Secrets(), "dns", a.Name)
	if a.Kind == "cloudflare" {
		return base + ".ini", dns.WriteCloudflareINI(base+".ini", token)
	}
	return base + ".json", dns.WriteSecret(base+".json", dns.Secret{Kind: a.Kind, Token: token})
}

func dnsAccountEditCmd(e *env) *cobra.Command {
	o := &acctOpts{}
	c := &cobra.Command{
		Use:   "edit [name]",
		Short: "rename, relabel, rotate the token, or change the default proxy mode",
		Long: "--rename updates every domain that names the account; it is refused while an edge stack holds a\n" +
			"certbot copy of its token (renewal configs name that file) unless --force. --token-file verifies the\n" +
			"new token, then replaces the secret file and every edge stack copy.",
		Annotations: map[string]string{annSynopsis: "edit <name> [--rename N] [--label L] [--token-file F] [--default-proxied on|off]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			name, err := e.pickAccount(st, args, "Which account?")
			if err != nil {
				return err
			}
			fl := cmd.Flags()
			if !fl.Changed("rename") && !fl.Changed("label") && !fl.Changed("token-file") && !fl.Changed("default-proxied") {
				if err := ui.Need("a change", "--rename N, --label L, --token-file F or --default-proxied on|off"); err != nil {
					return err
				}
				a := st.DNSAccount(name)
				v, err := ui.Select(ui.SelectOpts{Title: "Change what?", Options: []ui.Option{
					{Value: "label", Label: "Label", Hint: firstNonEmpty(a.Label, "none")},
					{Value: "token", Label: "Rotate the token", Hint: "verified before it replaces the old one"},
					{Value: "rename", Label: "Rename", Hint: a.Name},
					{Value: "proxied", Label: "Default proxy mode", Hint: map[bool]string{true: "proxied", false: "DNS only"}[a.DefaultProxied], Disabled: map[bool]string{true: "", false: "cloudflare only"}[a.Kind == "cloudflare"]},
				}})
				if err != nil {
					return err
				}
				switch v {
				case "label":
					if o.label, err = ui.Input(ui.InputOpts{Title: "Label", Default: a.Label}); err != nil {
						return err
					}
					_ = fl.Set("label", o.label)
				case "rename":
					if o.rename, err = ui.Input(ui.InputOpts{Title: "New name", Validate: checkAccountName}); err != nil {
						return err
					}
					_ = fl.Set("rename", o.rename)
				case "proxied":
					o.proxied = map[bool]string{true: "off", false: "on"}[a.DefaultProxied]
					_ = fl.Set("default-proxied", o.proxied)
				case "token":
					k, _ := dns.KindOf(a.Kind)
					t, err := ui.Input(ui.InputOpts{Title: "New token", Secret: true, Note: k.Scopes})
					if err != nil {
						return err
					}
					return e.rotate(ctx, name, t)
				}
			}
			if fl.Changed("token-file") {
				a := st.DNSAccount(name)
				t, err := readTokenFlag(o.tokenFile, a.Kind)
				if err != nil {
					return err
				}
				if err := e.rotate(ctx, name, t); err != nil {
					return err
				}
			}
			if !fl.Changed("rename") && !fl.Changed("label") && !fl.Changed("default-proxied") {
				return nil
			}
			return e.withLock(ctx, true, func() error {
				st, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				a := st.DNSAccount(name)
				if a == nil {
					return errors.New("DNS account " + name + " is gone")
				}
				if fl.Changed("label") {
					a.Label = o.label
				}
				if fl.Changed("default-proxied") {
					if a.Kind != "cloudflare" {
						return &UsageError{Msg: "--default-proxied is for cloudflare accounts"}
					}
					if a.DefaultProxied, err = parseOnOff("--default-proxied", o.proxied); err != nil {
						return err
					}
				}
				if fl.Changed("rename") && o.rename != name {
					if err := checkAccountName(o.rename); err != nil {
						return &UsageError{Msg: err.Error()}
					}
					if st.DNSAccount(o.rename) != nil {
						return &UsageError{Msg: "DNS account " + o.rename + " exists"}
					}
					if cs := stackCopies(st, name); len(cs) > 0 && !e.force {
						return errors.New("certbot renewal configs name " + strings.Join(cs, ", ") + " — renaming would leave them on the old name\n" +
							ui.SymArrow + " rename anyway with --force (the old copies stay and keep renewing until the certificates are reissued)")
					}
					if a.Secret == e.secretPath(name) {
						if err := os.Rename(a.Secret, e.secretPath(o.rename)); err != nil && !os.IsNotExist(err) {
							return err
						}
						a.Secret = e.secretPath(o.rename)
					}
					a.Name = o.rename
					for i := range st.Domains {
						if st.Domains[i].Account == name {
							st.Domains[i].Account = o.rename
						}
					}
				}
				if err := model.Save(e.paths, st); err != nil {
					return err
				}
				ui.Done("DNS account " + ui.Bold(a.Name) + " updated")
				return nil
			})
		},
	}
	fl := c.Flags()
	fl.StringVar(&o.rename, "rename", "", "new name (domains follow)")
	fl.StringVar(&o.label, "label", "", "new label")
	fl.StringVar(&o.tokenFile, "token-file", "", "file holding the new token")
	fl.StringVar(&o.proxied, "default-proxied", "", "cloudflare: on or off")
	return c
}

// rotate verifies token and replaces the account's secret and every edge
// stack copy of it.
func (e *env) rotate(ctx context.Context, name, token string) error {
	return e.withLock(ctx, true, func() error {
		st, err := model.Load(e.paths)
		if err != nil {
			return err
		}
		a := st.DNSAccount(name)
		if a == nil {
			return errors.New("DNS account " + name + " is gone")
		}
		if a.Kind == "manual" {
			return &UsageError{Msg: "a manual account has no token"}
		}
		if token == "" {
			return &UsageError{Msg: "no token given (--token-file FILE)"}
		}
		if err := dnsVerify(ctx, a.Kind, token); err != nil {
			return err
		}
		old, _ := dns.ReadSecret(a.Secret)
		if strings.HasSuffix(a.Secret, ".ini") {
			if err := edge.WriteToken(filepath.Dir(filepath.Dir(a.Secret)), token); err != nil {
				return err
			}
		} else if err := dns.WriteSecret(a.Secret, dns.Secret{Kind: a.Kind, Token: token}); err != nil {
			return err
		}
		n := 0
		for _, ed := range st.Edges {
			// edge init may have copied this account's token into a stack's
			// own secrets/cloudflare.ini, which renewals read by path.
			if old.Token != "" && a.Kind == "cloudflare" && edge.ReadToken(ed.Dir) == old.Token &&
				filepath.Clean(a.Secret) != filepath.Clean(filepath.Join(ed.Dir, "secrets", "cloudflare.ini")) {
				if err := edge.WriteToken(ed.Dir, token); err != nil {
					return err
				}
			}
			if len(stackCopies(&model.State{Edges: []model.Edge{ed}}, name)) == 0 {
				continue
			}
			if _, err := writeStackCopy(ed.Dir, *a, token); err != nil {
				return err
			}
			n++
		}
		ui.Done("token of " + ui.Bold(name) + " rotated" + ui.Muted(" ("+strconv.Itoa(n)+" edge stack "+either(n, "copy", "copies")+" updated)"))
		return nil
	})
}

// ── account rm ──────────────────────────────────────────────────────────────

func dnsAccountRmCmd(e *env) *cobra.Command {
	c := &cobra.Command{
		Use:   "rm [name]",
		Short: "remove a DNS account (refused while a domain uses it, unless --force)",
		Long: "Deletes the account and its secret file under /etc/ngitool/dns (an adopted edge stack\n" +
			"cloudflare.ini stays where it is). Domains that name it are refused unless --force, which leaves\n" +
			"them without an account (the next lookup asks every account again).",
		Annotations: map[string]string{annSynopsis: "rm <name> [--force]"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			name, err := e.pickAccount(st, args, "Remove which account?")
			if err != nil {
				return err
			}
			if ds := st.DomainsOf(name); len(ds) > 0 && !e.force {
				return &ExitError{Code: ExitFail, Msg: "DNS account " + name + " owns " + strings.Join(ds, ", ") +
					"\n" + ui.SymArrow + " move them first (ngitool domain edit <zone> --account OTHER), or pass --force to leave them without an account"}
			}
			if ok, err := ui.Sure(e.yes, "Remove DNS account "+name+"?", "its token file is deleted"); err != nil || !ok {
				if err == nil {
					err = errCancelled
				}
				return err
			}
			return e.withLock(ctx, true, func() error {
				st, err := model.Load(e.paths)
				if err != nil {
					return err
				}
				a := st.DNSAccount(name)
				if a == nil {
					return errors.New("DNS account " + name + " is gone")
				}
				if a.Secret == e.secretPath(name) {
					if err := dns.RemoveSecret(a.Secret); err != nil {
						return err
					}
				}
				out := st.DNSAccounts[:0]
				for _, x := range st.DNSAccounts {
					if x.Name != name {
						out = append(out, x)
					}
				}
				st.DNSAccounts = out
				for i := range st.Domains {
					if st.Domains[i].Account == name {
						st.Domains[i].Account = ""
					}
				}
				if err := model.Save(e.paths, st); err != nil {
					return err
				}
				ui.Done("DNS account " + name + " removed")
				if cs := stackCopies(st, name); len(cs) > 0 {
					ui.Hint("certbot copies stay for renewals: " + strings.Join(cs, ", "))
				}
				return nil
			})
		},
	}
	return c
}

// ── zones ───────────────────────────────────────────────────────────────────

func dnsZonesCmd(e *env) *cobra.Command {
	var asJSON bool
	var account string
	c := &cobra.Command{
		Use:         "zones",
		Short:       "the zones each DNS account can see, and which domain record owns each",
		Annotations: map[string]string{annSynopsis: "zones [--account A] [--json]"},
		Args:        noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			st, err := model.Load(e.paths)
			if err != nil {
				return err
			}
			accts := e.accounts(ctx, st, !asJSON)
			if account != "" {
				a := accountNamed(accts, account)
				if a == nil {
					return &UsageError{Msg: "no DNS account " + account + " — see: ngitool dns account ls"}
				}
				accts = []*dnsAcct{a}
			}
			type zoneRow struct {
				Account string `json:"account"`
				Zone    string `json:"zone"`
				ID      string `json:"id,omitempty"`
				Domain  bool   `json:"recorded"`
				Owner   string `json:"owner,omitempty"`
			}
			rows := []zoneRow{}
			var errs []string
			fetch := func() {
				for _, a := range accts {
					if !a.caps().Records {
						for _, d := range st.DomainsOf(a.Name) {
							rows = append(rows, zoneRow{Account: a.label(), Zone: d, Domain: true, Owner: a.Name})
						}
						continue
					}
					p, err := a.provider()
					var zs []model.Zone
					if err == nil {
						zs, err = p.Zones(ctx)
					}
					if err != nil {
						errs = append(errs, a.label()+": "+err.Error())
						continue
					}
					for _, z := range zs {
						r := zoneRow{Account: a.label(), Zone: z.Name, ID: z.ID}
						if d := st.Domain(z.Name); d != nil {
							r.Domain, r.Owner = true, d.Account
						}
						rows = append(rows, r)
					}
				}
				sort.SliceStable(rows, func(i, j int) bool { return rows[i].Zone < rows[j].Zone })
			}
			if asJSON {
				fetch()
				return printJSON(rows)
			}
			_ = ui.Task("Asking "+strconv.Itoa(len(accts))+" DNS "+either(len(accts), "account", "accounts"), func(*ui.TaskCtl) error { fetch(); return nil })
			for _, m := range errs {
				ui.Warning(m)
			}
			ui.Heading("Zones", strconv.Itoa(len(rows)))
			seen := map[string]int{}
			for _, r := range rows {
				seen[r.Zone]++
			}
			var t [][]string
			for _, r := range rows {
				note := ui.Muted("not recorded")
				switch {
				case r.Owner != "":
					note = ui.OK(ui.SymOK) + " domain, account " + r.Owner
				case r.Domain:
					note = ui.Warn("domain without an account")
				}
				if seen[r.Zone] > 1 {
					note += " " + ui.Warn("· seen by "+strconv.Itoa(seen[r.Zone])+" accounts (CERT-09)")
				}
				t = append(t, []string{ui.Bold(r.Zone), r.Account, note})
			}
			ui.PrintTable(t, ui.TableOpts{Indent: 2, Header: []string{"ZONE", "ACCOUNT", "DOMAIN"}})
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	c.Flags().StringVar(&account, "account", "", "only this account")
	return c
}
