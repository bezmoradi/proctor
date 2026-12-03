//go:build !unix

package main

import "io/fs"

const openFlags = 0

func links(fi fs.FileInfo) (int64, bool) {
	return 0, false
}
