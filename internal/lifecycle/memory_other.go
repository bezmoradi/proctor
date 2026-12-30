//go:build !darwin && !linux

package lifecycle

import (
	"fmt"
	"runtime"
)

func AvailableMemory() (int64, error) {
	return 0, fmt.Errorf("Proctor can't tell how much memory is available on %s", runtime.GOOS)
}

func NeverRefused(int64) error {
	return fmt.Errorf("Proctor can't tell when %s refuses memory", runtime.GOOS)
}
