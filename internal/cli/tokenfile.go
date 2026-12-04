package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
)

// tokenFileLimit bounds what --token-file reads: a token line, not a file.
const tokenFileLimit = 64 << 10

// readTokenFile reads --token-file without letting a sudo caller use root's
// rights to read a file they could not: the path must not be a symlink, and
// when ngitool runs as root on behalf of a sudo user (SUDO_UID), the file
// must belong to that user.
func readTokenFile(p string) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("--token-file %s: %w (it must be a regular file, not a symlink)", p, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("--token-file %s is not a regular file", p)
	}
	if err := tokenFileAllowed(fi, os.Geteuid(), os.Getenv("SUDO_UID")); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(f, tokenFileLimit))
}

func tokenFileAllowed(fi os.FileInfo, euid int, sudoUID string) error {
	if euid != 0 || sudoUID == "" {
		return nil
	}
	caller, err := strconv.ParseUint(sudoUID, 10, 32)
	if err != nil {
		return fmt.Errorf("SUDO_UID %q is not a number", sudoUID)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if uint64(st.Uid) == caller {
		return nil
	}
	return fmt.Errorf("--token-file %s belongs to uid %d — through sudo, only a file of your own (uid %d) is read", fi.Name(), st.Uid, caller)
}
