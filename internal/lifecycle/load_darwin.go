package lifecycle

import (
	"encoding/binary"
	"fmt"
	"syscall"
)

const (
	loadCounts     = 3
	loadScaleAt    = 16
	loadAverageLen = 24
)

func LoadAverage() (float64, error) {
	const name = "vm.loadavg"
	raw, err := syscall.Sysctl(name)
	if err != nil {
		return 0, fmt.Errorf("sysctl %s: %w", name, err)
	}
	if len(raw) < loadCounts*4 || len(raw) > loadAverageLen {
		return 0, fmt.Errorf("sysctl %s gave %d bytes", name, len(raw))
	}
	whole := make([]byte, loadAverageLen)
	copy(whole, raw)
	scale := binary.LittleEndian.Uint64(whole[loadScaleAt:])
	if scale == 0 {
		return 0, fmt.Errorf("sysctl %s gave no scale", name)
	}
	return float64(binary.LittleEndian.Uint32(whole)) / float64(scale), nil
}
