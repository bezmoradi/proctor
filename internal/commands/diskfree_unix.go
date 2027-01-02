//go:build darwin || linux

package commands

import "syscall"

func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return sizeOf(st.Bavail, st.Bsize), nil
}

func sizeOf[N int64 | uint32](blocks uint64, each N) int64 {
	return int64(blocks) * int64(each)
}
