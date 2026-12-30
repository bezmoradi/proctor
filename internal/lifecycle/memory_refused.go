//go:build darwin || linux

package lifecycle

import (
	"fmt"
	"syscall"
)

const beyondAnyNeed = 1 << 40

func neverLimited() error {
	for _, limit := range []struct {
		of   int
		name string
	}{{syscall.RLIMIT_AS, "address space (ulimit -v)"}, {syscall.RLIMIT_DATA, "data (ulimit -d)"}} {
		var set syscall.Rlimit
		if err := syscall.Getrlimit(limit.of, &set); err != nil {
			return fmt.Errorf("the limit on a process's %s can't be read: %w", limit.name, err)
		}
		if set.Cur < beyondAnyNeed {
			return fmt.Errorf("a process's %s is limited to %d bytes", limit.name, set.Cur)
		}
	}
	return nil
}
