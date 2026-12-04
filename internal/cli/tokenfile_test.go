package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestTokenFileRefusesSymlinksAndOtherUsersFiles(t *testing.T) {
	dir := t.TempDir()
	tok := filepath.Join(dir, "token")
	if err := os.WriteFile(tok, []byte("dns_cloudflare_api_token = abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(tok); err != nil && os.Getenv("SUDO_UID") == "" {
		t.Fatalf("plain file refused: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(tok, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(link); err == nil {
		t.Error("symlink read")
	}

	fi, err := os.Stat(tok)
	if err != nil {
		t.Fatal(err)
	}
	owner := os.Getuid()
	if err := tokenFileAllowed(fi, 0, "4242"); owner != 4242 && err == nil {
		t.Error("as root for sudo uid 4242: another user's file was allowed")
	}
	if err := tokenFileAllowed(fi, 0, strconv.Itoa(owner)); err != nil {
		t.Errorf("caller's own file refused: %v", err)
	}
	if err := tokenFileAllowed(fi, 0, ""); err != nil {
		t.Errorf("plain root (no sudo) refused: %v", err)
	}
	if err := tokenFileAllowed(fi, 1000, "4242"); err != nil {
		t.Errorf("not root: no rule, got %v", err)
	}
}
