package toolpath

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const maxLinks = 40

func OwnFolder() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	for range maxLinks {
		fi, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return filepath.Dir(p), nil
		}
		target, err := os.Readlink(p)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		p = target
	}
	return "", fmt.Errorf("%s: more than %d symbolic links lead to the program", p, maxLinks)
}
