//go:build unix

package modfiles

import (
	"os"
	"syscall"
)

// keepOwner gives the new file the owner of the file it replaces, so a
// server running as another user can still rewrite its configs.
func keepOwner(f *os.File, old os.FileInfo) {
	if st, ok := old.Sys().(*syscall.Stat_t); ok {
		f.Chown(int(st.Uid), int(st.Gid))
	}
}
