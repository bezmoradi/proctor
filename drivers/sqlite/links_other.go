//go:build !unix

package sqlite

import "io/fs"

func links(fi fs.FileInfo) (int64, bool) {
	return 0, false
}
