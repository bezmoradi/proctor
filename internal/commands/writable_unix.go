//go:build unix

package commands

import "syscall"

const (
	accessSearch = 0x1
	accessWrite  = 0x2
)

func folderWritable(dir string) error {
	return syscall.Access(dir, accessWrite|accessSearch)
}
