package cli

import (
	"regexp"
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// certbotAllowed is what `ngitool certbot` passes on, per subcommand: flags
// that only read or act on certificates certbot already manages. Anything
// that runs a command (the *-hook options, except NgiTool's own DNS-01 hook),
// changes where certbot keeps its
// state or keys, or issues through another path is refused — the certbot
// container runs as root with every private key and the Cloudflare token
// mounted, and a deploy hook would even persist into the renewal config.
var certbotAllowed = map[string]map[string]bool{
	"certificates": {"--cert-name": true},
	"renew":        {"--cert-name": true, "--dry-run": true, "--force-renewal": true, "--no-random-sleep-on-renew": true},
	"delete":       {"--cert-name": true},
	"show_account": {},
}

// certbotHookRE is the one hook command that may pass: NgiTool's own DNS-01
// hook for a named account (renew --manual-auth-hook … rewrites a renewal
// config to it). Anything else that names a hook is refused.
var certbotHookRE = regexp.MustCompile(`^/usr/local/bin/ngitool dns acme-hook (auth|cleanup) --account [a-z0-9][a-z0-9-]{0,62}$`)

// certbotHookFlags are the hook options, with the phase their value must name.
var certbotHookFlags = map[string]string{"--manual-auth-hook": "auth", "--manual-cleanup-hook": "cleanup"}

// certbotAlways are harmless output flags allowed with every subcommand.
var certbotAlways = map[string]bool{"--non-interactive": true, "-n": true, "--quiet": true, "-q": true}

func checkCertbotArgs(args []string) error {
	refuse := func(why string) error {
		return &UsageError{Msg: why + "\n" + ui.SymArrow + " ngitool certbot passes only: certificates, renew [--cert-name N] [--dry-run] [--force-renewal], delete --cert-name N, show_account — issue with ngitool cert add"}
	}
	if len(args) == 0 {
		return nil
	}
	sub := args[0]
	allowed, ok := certbotAllowed[sub]
	if !ok {
		return refuse("certbot " + sub + " is not passed through")
	}
	hasName := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		low := strings.ToLower(name)
		if phase, ok := certbotHookFlags[low]; ok && sub == "renew" {
			if !hasValue {
				if i+1 >= len(args) {
					return refuse(name + " needs a value")
				}
				i++
				value = args[i]
			}
			if m := certbotHookRE.FindStringSubmatch(value); m == nil || m[1] != phase {
				return refuse(name + " passes only NgiTool's own hook: " + hookCommand(phase, "<account>"))
			}
			continue
		}
		switch {
		case strings.Contains(low, "hook"), strings.HasPrefix(low, "--manual"),
			low == "--config-dir", low == "--work-dir", low == "--logs-dir", low == "-c", low == "--config":
			return refuse(name + " is never passed to certbot (it runs commands or moves certbot's state)")
		case !strings.HasPrefix(a, "-"):
			return refuse("unexpected argument " + a)
		case !allowed[name] && !certbotAlways[name]:
			return refuse(name + " is not passed to certbot " + sub)
		}
		if name == "--cert-name" {
			if !hasValue {
				if i+1 >= len(args) {
					return refuse("--cert-name needs a value")
				}
				i++
				value = args[i]
			}
			if err := certs.ValidName(value); err != nil {
				return refuse(err.Error())
			}
			hasName = true
		}
	}
	if sub == "delete" && !hasName {
		return refuse("certbot delete needs --cert-name")
	}
	return nil
}
