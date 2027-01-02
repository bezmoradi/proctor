//go:build !darwin && !linux

package commands

import (
	"fmt"
	"runtime"
)

func freeSpace(string) (int64, error) {
	return 0, fmt.Errorf("Proctor can't tell how much disk space is free on %s", runtime.GOOS)
}
