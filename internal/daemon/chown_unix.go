//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

// chownToDirOwner hands the command token to whoever owns the
// state dir (the console user on macOS, where the daemon runs
// as root), keeping 0600.
func chownToDirOwner(path, dir string) {
	fi, err := os.Stat(dir)
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		_ = os.Chown(path, int(st.Uid), int(st.Gid))
	}
}
