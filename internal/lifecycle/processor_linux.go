package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	ticksPerSecond  = 100
	userTicksField  = 11
	kernelTickField = 12
)

func processorTime(_ context.Context, pid int) (used time.Duration, runs bool, err error) {
	path := fmt.Sprintf("/proc/%d/stat", pid)
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	_, after, _ := strings.CutLast(string(text), ")")
	fields := strings.Fields(after)
	if len(fields) <= kernelTickField {
		return 0, false, fmt.Errorf("%s has too few fields", path)
	}
	var ticks float64
	for _, at := range []int{userTicksField, kernelTickField} {
		n, err := strconv.ParseUint(fields[at], 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("%s: %w", path, err)
		}
		ticks += float64(n)
	}
	return seconds(ticks / ticksPerSecond), true, nil
}
