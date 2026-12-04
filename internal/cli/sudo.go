package cli

import (
	"os"
	"os/user"
	"strconv"
)

// invoker is who asked for this run: the user behind sudo when NgiTool runs
// as root through it (the shared-tools wrapper runs `sudo -n ngitool …`),
// else the process's own user. It decides whose projects are "mine" in
// app link/scan and where `~` points; it never grants or drops privileges.
type invoker struct {
	Name string
	Home string
}

// Seams for tests.
var (
	geteuid    = os.Geteuid
	getenv     = os.Getenv
	lookupUser = user.Lookup
	userHome   = os.UserHomeDir
)

func whoInvoked() invoker {
	if geteuid() == 0 {
		if name := getenv("SUDO_USER"); name != "" && name != "root" {
			if u, err := lookupUser(name); err == nil && (getenv("SUDO_UID") == "" || getenv("SUDO_UID") == u.Uid) {
				return invoker{Name: u.Username, Home: u.HomeDir}
			}
		}
	}
	inv := invoker{Name: strconv.Itoa(geteuid())}
	if u, err := user.Current(); err == nil {
		inv.Name = u.Username
	}
	if h, err := userHome(); err == nil {
		inv.Home = h
	}
	return inv
}
