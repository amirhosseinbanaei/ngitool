package model

import (
	"path/filepath"
	"strings"
)

// OverlappingRoot is the adopted instance (other than id) whose directory
// on the host is hostRoot, contains it or sits inside it. Two instances
// sharing one directory (two containers bind-mounting the same conf.d)
// would each delete the other's managed files on every apply, because an
// apply removes every managed file its own render no longer lists.
func (s *State) OverlappingRoot(id, hostRoot string) *Adopted {
	if hostRoot == "" {
		return nil
	}
	a := filepath.Clean(hostRoot)
	for i := range s.Instances {
		x := &s.Instances[i]
		if x.ID == id || x.HostRoot == "" {
			continue
		}
		b := filepath.Clean(x.HostRoot)
		if a == b || within(a, b) || within(b, a) {
			return x
		}
	}
	return nil
}

func within(child, parent string) bool {
	return strings.HasPrefix(child, strings.TrimSuffix(parent, "/")+"/")
}
