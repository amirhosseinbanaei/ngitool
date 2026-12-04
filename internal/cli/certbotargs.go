package cli

import (
	"strings"

	"github.com/amirhosseinbanaei/NgiTool/internal/certs"
	"github.com/amirhosseinbanaei/NgiTool/internal/ui"
)

// certbotAllowed is what `ngitool certbot` passes on, per subcommand: flags
// that only read or act on certificates certbot already manages. Anything
// that runs a command (the *-hook options), changes where certbot keeps its
// state or keys, or issues through another path is refused — the certbot
// container runs as root with every private key mounted, and a deploy hook
// would even persist into the renewal config.
var certbotAllowed = map[string]map[string]bool{
	"certificates": {"--cert-name": true},
	"renew":        {"--cert-name": true, "--dry-run": true, "--force-renewal": true, "--no-random-sleep-on-renew": true},
	"delete":       {"--cert-name": true},
	"show_account": {},
}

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
