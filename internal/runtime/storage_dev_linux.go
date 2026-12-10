//go:build linux

package runtime

import (
	"os"
	"syscall"
)

// fileDev returns the device a file lives on. On Linux this is st_dev, which is
// exactly the value that changes when a mountpoint loses its volume: the path
// still resolves, but to the parent filesystem instead of the mounted one.
func fileDev(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
