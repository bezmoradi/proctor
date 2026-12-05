//go:build !unix

package fake

import "io/fs"

const openFlags = 0

func links(fi fs.FileInfo) (int64, bool) {
	return 0, false
}
