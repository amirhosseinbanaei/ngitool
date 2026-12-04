package edge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withRoot(t *testing.T, root bool) {
	t.Helper()
	old := asRoot
	asRoot = func() bool { return root }
	t.Cleanup(func() { asRoot = old })
}

func TestWriteTokenNeverFollowsASymlinkedSecretsDir(t *testing.T) {
	base := t.TempDir()
	stack := filepath.Join(base, "stack")
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(stack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(stack, "secrets")); err != nil {
		t.Fatal(err)
	}
	if err := WriteToken(stack, "tok"); err == nil {
		t.Fatal("WriteToken wrote through a symlinked secrets/")
	}
	fi, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("victim mode changed to %v", fi.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(victim, "cloudflare.ini")); err == nil {
		t.Error("cloudflare.ini written into the symlink target")
	}
}

func TestWriteTokenReplacesASymlinkedFileInsteadOfWritingThroughIt(t *testing.T) {
	base := t.TempDir()
	stack := filepath.Join(base, "stack")
	if err := os.MkdirAll(filepath.Join(stack, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, Layout{stack}.Token()); err != nil {
		t.Fatal(err)
	}
	if err := WriteToken(stack, "tok"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("symlink target overwritten: %q", b)
	}
	fi, err := os.Lstat(Layout{stack}.Token())
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm() != 0o600 {
		t.Errorf("token file not a regular 0600 file: %v %v", fi.Mode(), err)
	}
}

func TestWriteFileNoFollowRefusesASymlinkedDir(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileNoFollow(filepath.Join(link, "x.conf"), []byte("x"), 0o644); err == nil {
		t.Fatal("wrote through a symlinked directory")
	}
}

func TestSafeDirOwnershipRules(t *testing.T) {
	withRoot(t, true)
	if os.Geteuid() != 0 {
		t.Skip("ownership rules need files owned by root")
	}
	base := t.TempDir() // root-owned 0700 under sticky /tmp
	ok := filepath.Join(base, "edge")
	if err := os.MkdirAll(filepath.Join(ok, "conf", "conf.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SafeDir(ok); err != nil {
		t.Fatalf("root-owned stack refused: %v", err)
	}
	if err := SafeDir(filepath.Join(base, "not-yet")); err != nil {
		t.Fatalf("missing dir refused: %v", err)
	}

	writable := filepath.Join(base, "writable")
	if err := os.MkdirAll(writable, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(writable, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := SafeDir(writable); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Errorf("world-writable stack dir: %v", err)
	}

	other := filepath.Join(base, "other")
	if err := os.MkdirAll(filepath.Join(other, "stack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(other, 1234, 1234); err != nil {
		t.Fatal(err)
	}
	if err := SafeDir(filepath.Join(other, "stack")); err == nil || !strings.Contains(err.Error(), "uid 1234") {
		t.Errorf("ancestor owned by another user: %v", err)
	}

	link := filepath.Join(base, "link")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	if err := SafeDir(link); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlinked stack dir: %v", err)
	}

	secretsLink := filepath.Join(base, "edge2")
	if err := os.MkdirAll(secretsLink, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(secretsLink, "secrets")); err != nil {
		t.Fatal(err)
	}
	if err := SafeDir(secretsLink); err == nil {
		t.Error("symlinked secrets/ accepted")
	}

	withRoot(t, false)
	if err := SafeDir(writable); err != nil {
		t.Errorf("not root: no ownership rules, got %v", err)
	}
}
