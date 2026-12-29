package lifecycle

import (
	"fmt"
	"os"
	"syscall"
)

func AvailableMemory() (int64, error) {
	var pages int64
	for _, name := range []string{"vm.page_free_count", "vm.page_reusable_count", "vm.page_purgeable_count", "vm.page_pageable_external_count"} {
		littleEndian, err := syscall.Sysctl(name)
		if err != nil {
			return 0, fmt.Errorf("sysctl %s: %w", name, err)
		}
		var n int64
		for i := len(littleEndian) - 1; i >= 0; i-- {
			n = n<<8 | int64(littleEndian[i])
		}
		pages += n
	}
	return pages * int64(os.Getpagesize()), nil
}

func NeverRefused(int64) error { return neverLimited() }
