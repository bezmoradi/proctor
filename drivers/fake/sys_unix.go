//go:build unix

package fake

import (
	"io/fs"
	"syscall"
)

const openFlags = syscall.O_NONBLOCK

func links(fi fs.FileInfo) (int64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int64(st.Nlink), true
}
