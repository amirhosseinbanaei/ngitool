package edge

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// asRoot says whether the ownership rules apply: only a root process can be
// tricked into writing through another user's directory. Tests set it.
var asRoot = func() bool { return os.Geteuid() == 0 }

// SafeDir refuses a stack directory another user could steer, when NgiTool
// runs as root: the stack runs its compose file as root and NgiTool writes
// secrets and nginx files below it, so the directory, every directory above
// it and the stack's own conf/, conf/conf.d and secrets/ must be real
// directories (no symlinks) owned by root and not writable by group or
// others. A world-writable ancestor is accepted only with the sticky bit
// (/tmp): others cannot rename root's entries in it. Missing parts are fine
// (init creates them).
func SafeDir(dir string) error {
	if !asRoot() {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	l := Layout{abs}
	for _, p := range []string{filepath.Join(abs, "conf"), filepath.Join(abs, "conf", "conf.d"), l.Secrets()} {
		if err := checkOwned(p, false); err != nil {
			return err
		}
	}
	for p := abs; ; p = filepath.Dir(p) {
		if err := checkOwned(p, p != abs); err != nil {
			return err
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

func checkOwned(p string, ancestor bool) error {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		if ancestor {
			// A root-owned symlink above the stack (e.g. /var/run → /run)
			// cannot be changed by others; resolve and check its target.
			if uid, ok := ownerOf(fi); ok && uid == 0 {
				target, err := filepath.EvalSymlinks(p)
				if err != nil {
					return err
				}
				return checkOwned(target, true)
			}
		}
		return fmt.Errorf("%s is a symlink — the edge stack must live in real directories (refusing to write through it as root)", p)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", p)
	}
	if uid, ok := ownerOf(fi); ok && uid != 0 {
		return fmt.Errorf("%s belongs to uid %d — as root, NgiTool only runs and writes an edge stack in directories root owns (chown root:root, chmod go-w)", p, uid)
	}
	perm := fi.Mode().Perm()
	if perm&0o022 != 0 && !(ancestor && fi.Mode()&fs.ModeSticky != 0) {
		return fmt.Errorf("%s is writable by group or others (%v) — chmod go-w it first", p, perm)
	}
	return nil
}

func ownerOf(fi fs.FileInfo) (uint32, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Uid, true
	}
	return 0, false
}

// writeNoFollow replaces path with data without following a symlink at the
// path itself or at its directory: the directory must be a real directory
// and the file is written to a temp file next to it and renamed over it
// (a rename replaces a symlink rather than writing through it).
func writeNoFollow(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a real directory (symlink?) — refusing to write %s", dir, filepath.Base(path))
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// WriteFileNoFollow is writeNoFollow for callers outside the package (the
// cf-sync files written before the stack runs).
func WriteFileNoFollow(path string, data []byte, perm os.FileMode) error {
	return writeNoFollow(path, data, perm)
}

// mkdirNoFollow creates dir with mode (and its parents), then refuses it
// when it is not a real directory — so a planted symlink is never chmod'ed.
func mkdirNoFollow(dir string, mode os.FileMode) error {
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink — refusing to use it", dir)
	}
	if err := os.MkdirAll(dir, mode); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a real directory — refusing to use it", dir)
	}
	return os.Chmod(dir, mode)
}
