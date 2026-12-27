//go:build unix && !linux

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"proctor/internal/toolpath"
)

func processorTime(ctx context.Context, pid int) (used time.Duration, runs bool, err error) {
	ps, err := toolpath.Look("ps")
	if err != nil {
		return 0, false, err
	}
	cmd := exec.CommandContext(ctx, ps, "-o", "time=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"LC_ALL=C"}
	text, err := cmd.Output()
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("ps: %w", err)
	}
	var total float64
	for part := range strings.SplitSeq(strings.TrimSpace(string(text)), ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, false, fmt.Errorf("ps gave the time %q", text)
		}
		total = total*60 + n
	}
	return seconds(total), true, nil
}
