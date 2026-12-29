//go:build !darwin && !linux

package lifecycle

import (
	"fmt"
	"runtime"
)

func LoadAverage() (float64, error) {
	return 0, fmt.Errorf("Proctor can't tell the load of the computer on %s", runtime.GOOS)
}
