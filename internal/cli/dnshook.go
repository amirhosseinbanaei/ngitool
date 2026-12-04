package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/amirhosseinbanaei/NgiTool/internal/dns"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// HookSecretsIn is where the certbot container sees the per-account token
// copies (<stack>/secrets/dns/, mounted with ./secrets:/secrets:ro).
const HookSecretsIn = "/secrets/dns"

// hookCommand is the certbot --manual-*-hook value for an account: certbot
// stores it in the renewal config, so the container's renew loop runs it
// again every time the certificate renews.
func hookCommand(phase, account string) string {
	return "/usr/local/bin/ngitool dns acme-hook " + phase + " --account " + account
}

func dnsAcmeHookCmd(e *env) *cobra.Command {
	var account, secrets string
	var wait time.Duration
	c := &cobra.Command{
		Use:   "acme-hook auth|cleanup",
		Short: "certbot's DNS-01 hook for DigitalOcean and Hetzner accounts (run by certbot, not by hand)",
		Long: "Runs inside the edge stack's certbot container as --manual-auth-hook / --manual-cleanup-hook. Reads\n" +
			"CERTBOT_DOMAIN and CERTBOT_VALIDATION, sets (auth) or deletes (cleanup) the _acme-challenge TXT record\n" +
			"through the account's provider, and after auth waits until every authoritative name server answers\n" +
			"with the value. The token comes from <secrets-dir>/<account>.json; no NgiTool state is read.",
		Hidden:      true,
		Annotations: map[string]string{annSynopsis: "acme-hook auth|cleanup --account A"},
		Args:        maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || (args[0] != "auth" && args[0] != "cleanup") {
				return &UsageError{Msg: "usage: ngitool dns acme-hook auth|cleanup --account NAME"}
			}
			if err := checkAccountName(account); err != nil {
				return &UsageError{Msg: "--account: " + err.Error()}
			}
			domain, value := os.Getenv("CERTBOT_DOMAIN"), os.Getenv("CERTBOT_VALIDATION")
			if domain == "" || value == "" {
				return errors.New("CERTBOT_DOMAIN and CERTBOT_VALIDATION are not set — certbot runs this hook, not a person")
			}
			sec, err := dns.ReadSecret(filepath.Join(secrets, account+".json"))
			if err != nil {
				if s2, err2 := dns.ReadSecret(filepath.Join(secrets, account+".ini")); err2 == nil {
					sec, err = s2, nil
				}
			}
			if err != nil {
				return fmt.Errorf("DNS account %s: %w", account, err)
			}
			kind := firstNonEmpty(sec.Kind, "cloudflare")
			p, err := dns.New(kind, sec)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			z, err := p.FindZone(ctx, domain)
			if err != nil {
				return err
			}
			if z == nil {
				return fmt.Errorf("DNS account %s (%s) does not see a zone for %s", account, kind, domain)
			}
			name := dns.ChallengeName(domain)
			if args[0] == "cleanup" {
				if err := p.DeleteTXT(ctx, *z, name, value); err != nil {
					return err
				}
				fmt.Fprintln(ui.Errw, "ngitool: removed TXT "+name)
				return nil
			}
			if err := p.SetTXT(ctx, *z, name, value); err != nil {
				return err
			}
			if wait <= 0 {
				fmt.Fprintln(ui.Errw, "ngitool: set TXT "+name+" ("+kind+", zone "+z.Name+"), not waiting (--wait 0)")
				return nil
			}
			fmt.Fprintln(ui.Errw, "ngitool: set TXT "+name+" ("+kind+", zone "+z.Name+"), waiting for the name servers")
			if err := (dns.Waiter{Timeout: wait}).Wait(ctx, z.Name, name, value); err != nil {
				return err
			}
			fmt.Fprintln(ui.Errw, "ngitool: "+name+" is visible on every name server of "+z.Name)
			return nil
		},
	}
	c.Flags().StringVar(&account, "account", "", "the DNS account")
	c.Flags().StringVar(&secrets, "secrets-dir", HookSecretsIn, "directory holding <account>.json")
	c.Flags().DurationVar(&wait, "wait", 3*time.Minute, "how long to wait for the TXT on the authoritative name servers (0: do not wait)")
	return c
}
