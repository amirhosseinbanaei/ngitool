package dns

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Secret is what an account authenticates with. Kind is set in the copies
// written into an edge stack (secrets/dns/<account>.json), which the
// certbot hook reads without NgiTool's state.
type Secret struct {
	Kind  string `json:"kind,omitempty"`
	Token string `json:"token"`
}

var iniTokenRE = regexp.MustCompile(`(?m)^\s*dns_cloudflare_api_token\s*=\s*(\S+)`)

// Placeholder is the token an edge stack's cloudflare.ini holds before one
// is set.
const Placeholder = "PASTE_TOKEN_HERE"

// ReadSecret reads an account's secret file: <name>.json, or a certbot
// cloudflare .ini (an edge stack's secrets/cloudflare.ini adopted as an
// account, kept where it is). Symlinks are refused.
func ReadSecret(p string) (Secret, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Secret{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return Secret{}, err
	}
	if strings.HasSuffix(p, ".ini") {
		m := iniTokenRE.FindSubmatch(b)
		if m == nil || string(m[1]) == Placeholder {
			return Secret{}, fmt.Errorf("%s holds no token", p)
		}
		return Secret{Kind: "cloudflare", Token: string(m[1])}, nil
	}
	var s Secret
	if err := json.Unmarshal(b, &s); err != nil {
		return Secret{}, fmt.Errorf("%s is not a secret file", p)
	}
	if s.Token == "" {
		return Secret{}, fmt.Errorf("%s holds no token", p)
	}
	return s, nil
}

// WriteSecret writes s to p: 0600 in a 0700 directory, never through a
// symlink, atomically.
func WriteSecret(p string, s Secret) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writePrivate(p, append(b, '\n'))
}

// WriteCloudflareINI writes the credentials file certbot-dns-cloudflare
// reads, 0600 in a 0700 directory.
func WriteCloudflareINI(p, token string) error {
	body := "# Written by NgiTool for certbot DNS-01 — do not edit; rotate with: ngitool dns account edit\n" +
		"dns_cloudflare_api_token = " + token + "\n"
	return writePrivate(p, []byte(body))
}

func writePrivate(p string, b []byte) error {
	dir := filepath.Dir(p)
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink — refusing to write a secret there", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file — refusing to write a secret there", p)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(p)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(b); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	return os.Rename(name, p)
}

// RemoveSecret deletes a secret file; a missing one is not an error.
func RemoveSecret(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
