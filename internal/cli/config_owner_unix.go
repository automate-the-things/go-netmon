//go:build unix

package cli

import (
	"os"
	"syscall"
)

// isPrivateDir reports whether only the user of this process can change the
// entries of dir. The group bits also cover an access control list.
func isPrivateDir(dir *os.Root) bool {
	info, err := dir.Stat(".")
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0o022 == 0
}
