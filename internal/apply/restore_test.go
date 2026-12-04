package apply

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A restore recreates removed directories 0755 and files with their old
// mode, not root-only 0700: nginx in an unprivileged image must read them.
func TestRestoreKeepsModes(t *testing.T) {
	dir := t.TempDir()
	loc := filepath.Join(dir, "conf", "locations", "app.example.com")
	if err := os.MkdirAll(loc, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(loc, "api.conf")
	if err := os.WriteFile(file, []byte("location /api/ {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(dir, "conf", "custom.conf")
	if err := os.WriteFile(custom, []byte("# mine\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	m, err := takeSnapshot(filepath.Join(dir, "backups"), "ctr:front", time.Now(), "t", "t", []string{file}, []string{custom}, filepath.Join(dir, "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The apply removed the last path route and its directory.
	if err := os.RemoveAll(loc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(custom, []byte("# changed\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := m.restore(func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(loc); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("restored dir mode: %v %v", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("restored file mode: %v %v", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(custom); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("a file keeps the mode it had: %v %v", fi.Mode().Perm(), err)
	}
}
