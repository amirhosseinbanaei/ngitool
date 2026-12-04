package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/amirhosseinbanaei/NgiTool/internal/execx"
)

// ConfigCheck runs `compose … config -q`: it validates the project and
// prints nothing, so the resolved environment is never even read (DOCK-04).
func ConfigCheck(ctx context.Context, r execx.Runner, b Bin, p Project) error {
	res := r.Run(ctx, b.Name, b.Argv(append(p.Args(), "config", "-q")), p.Opts())
	if res.Code != 0 {
		return &ReadError{Tail: execx.Tail(res, 3)}
	}
	return nil
}

// CheckWith validates p as it would be with path's content replaced by
// data: data goes to a temporary file beside path (same directory, so
// relative paths in it resolve the same), which takes path's place in the
// -f list for one `config -q`, and is removed again.
func CheckWith(ctx context.Context, r execx.Runner, b Bin, p Project, path string, data []byte) error {
	i := -1
	for j, f := range p.Files {
		if filepath.Clean(f) == filepath.Clean(path) {
			i = j
		}
	}
	if i < 0 {
		return fmt.Errorf("%s is not one of the app's -f files", path)
	}
	ext := filepath.Ext(path)
	tmp, err := os.CreateTemp(filepath.Dir(realPath(path)), "."+strings.TrimSuffix(filepath.Base(path), ext)+".ngitool-check-*"+ext)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	q := p
	q.Files = append([]string{}, p.Files...)
	q.Files[i] = tmp.Name()
	return ConfigCheck(ctx, r, b, q)
}

// realPath is path with symlinks resolved, so a write replaces the file a
// link points to rather than the link.
func realPath(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}

// ErrChanged is a compose file that changed between reading and writing.
var ErrChanged = errors.New("the file changed while NgiTool was editing it — run the command again")

// WriteInPlace replaces a project's compose file with data: it must still
// hold want, a copy goes to backupDir/<UTC time>-<name> (0600 in a 0700
// dir), then data is written to a temporary file beside it with the
// original's mode and owner and renamed over it. The project's files
// belong to other users: they are never chowned to root.
func WriteInPlace(path string, want, data []byte, backupDir string, now time.Time) (string, error) {
	real := realPath(path)
	cur, err := os.ReadFile(real)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(cur, want) {
		return "", ErrChanged
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", err
	}
	backup := filepath.Join(backupDir, now.UTC().Format("20060102T150405.000000000Z")+"-"+filepath.Base(real))
	if err := os.WriteFile(backup, cur, 0o600); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	if err := replaceFile(real, data, st); err != nil {
		return backup, err
	}
	return backup, nil
}

// Restore puts a backup back over path (temp + rename, mode and owner kept).
func Restore(path, backup string) error {
	real := realPath(path)
	b, err := os.ReadFile(backup)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	return replaceFile(real, b, st)
}

func replaceFile(real string, data []byte, st os.FileInfo) error {
	tmp, err := os.CreateTemp(filepath.Dir(real), "."+filepath.Base(real)+".ngitool-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, st.Mode().Perm()); err != nil {
		return err
	}
	if sys, isSys := st.Sys().(*syscall.Stat_t); isSys {
		if err := os.Lchown(name, int(sys.Uid), int(sys.Gid)); err != nil && os.Geteuid() == 0 {
			return fmt.Errorf("keeping the owner of %s: %w", real, err)
		}
	}
	if err := os.Rename(name, real); err != nil {
		return err
	}
	ok = true
	return nil
}
