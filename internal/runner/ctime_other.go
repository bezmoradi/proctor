//go:build !darwin && !linux

package runner

import "os"

func changeTime(os.FileInfo) (int64, bool) {
	return 0, false
}
