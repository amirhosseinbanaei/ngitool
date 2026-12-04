package cli

import (
	"errors"
	"os/user"
	"path/filepath"
	"testing"
)

func fakeSudo(t *testing.T, euid int, env map[string]string, users map[string]*user.User) {
	t.Helper()
	pe, pg, pl, ph := geteuid, getenv, lookupUser, userHome
	t.Cleanup(func() { geteuid, getenv, lookupUser, userHome = pe, pg, pl, ph })
	geteuid = func() int { return euid }
	getenv = func(k string) string { return env[k] }
	lookupUser = func(n string) (*user.User, error) {
		if u, ok := users[n]; ok {
			return u, nil
		}
		return nil, errors.New("unknown user")
	}
	userHome = func() (string, error) { return "/root", nil }
}

func TestSudoCallerIsMeAndOwnsTilde(t *testing.T) {
	erfan := &user.User{Username: "erfan", Uid: "1005", HomeDir: "/home/erfan"}
	fakeSudo(t, 0, map[string]string{"SUDO_USER": "erfan", "SUDO_UID": "1005"}, map[string]*user.User{"erfan": erfan})
	if got := currentUser(); got != "erfan" {
		t.Errorf("me under sudo: %q", got)
	}
	if p, err := expandPath("~/shop"); err != nil || p != filepath.Join("/home/erfan", "shop") {
		t.Errorf("~ under sudo: %q %v", p, err)
	}

	// A SUDO_UID that does not match the name is not trusted.
	fakeSudo(t, 0, map[string]string{"SUDO_USER": "erfan", "SUDO_UID": "0"}, map[string]*user.User{"erfan": erfan})
	if p, _ := expandPath("~/shop"); p != "/root/shop" {
		t.Errorf("mismatched SUDO_UID must fall back to root's home: %q", p)
	}
	// Not root: SUDO_USER means nothing.
	fakeSudo(t, 1005, map[string]string{"SUDO_USER": "someone"}, nil)
	if whoInvoked().Home != "/root" {
		t.Error("non-root run uses its own home")
	}
}
