package runner

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"proctor/internal/toolpath"
)

const processListWait = 2 * time.Second

type process struct {
	pid, parent             int
	state, elapsed, program string
}

func (s *scrubber) programsUnder(pid int) string {
	list, err := s.processes()
	if err != nil {
		return "the programs it was running can't be listed: " + err.Error()
	}
	under := map[int]bool{pid: true}
	var lines []string
	for grew := true; grew; {
		grew = false
		for _, p := range list {
			if under[p.pid] || !under[p.parent] {
				continue
			}
			under[p.pid], grew = true, true
			lines = append(lines, fmt.Sprintf("  %s (pid %d, started by %d, state %s, running for %s)", p.program, p.pid, p.parent, p.state, p.elapsed))
		}
	}
	self := slices.IndexFunc(list, func(p process) bool { return p.pid == pid })
	if self < 0 {
		return "it had already ended"
	}
	own := fmt.Sprintf("it was pid %d in state %s, running ", pid, list[self].state)
	if len(lines) == 0 {
		return own + "no program"
	}
	return own + "these programs:\n" + strings.Join(lines, "\n")
}

func (s *scrubber) processes() ([]process, error) {
	ps, err := toolpath.Look("ps")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), processListWait)
	defer cancel()
	b, err := exec.CommandContext(ctx, ps, "-A", "-o", "pid=", "-o", "ppid=", "-o", "stat=", "-o", "etime=", "-o", "comm=").Output()
	if err != nil {
		return nil, fmt.Errorf("ps failed: %w", err)
	}
	var list []process
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			return nil, fmt.Errorf("ps gave an unreadable process id %q", f[0])
		}
		parent, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, fmt.Errorf("ps gave an unreadable parent process id %q", f[1])
		}
		list = append(list, process{pid: pid, parent: parent, state: f[2], elapsed: f[3], program: filepath.Base(s.cleanProgramName(strings.Join(f[4:], " ")))})
	}
	return list, nil
}
