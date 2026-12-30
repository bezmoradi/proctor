package lifecycle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type memoryFiles struct{ top, limit, used, cache string }

var (
	unifiedGroup = memoryFiles{"/sys/fs/cgroup", "memory.max", "memory.current", "inactive_file"}
	memoryGroup  = memoryFiles{"/sys/fs/cgroup/memory", "memory.limit_in_bytes", "memory.usage_in_bytes", "total_inactive_file"}
)

func AvailableMemory() (int64, error) {
	kilobytes, err := entry("/proc/meminfo", "MemAvailable:")
	if err != nil {
		return 0, err
	}
	least := kilobytes * 1024
	groups, err := os.ReadFile("/proc/self/cgroup")
	if errors.Is(err, fs.ErrNotExist) {
		return least, nil
	}
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(groups)) {
		_, rest, _ := strings.Cut(strings.TrimSpace(line), ":")
		controllers, group, _ := strings.Cut(rest, ":")
		files := memoryGroup
		if controllers == "" {
			files = unifiedGroup
		} else if !slices.Contains(strings.Split(controllers, ","), "memory") {
			continue
		}
		for at := path.Clean("/" + group); ; at = path.Dir(at) {
			left, limited, err := files.left(files.top + at)
			if err != nil {
				return 0, err
			}
			if limited {
				least = min(least, left)
			}
			if at == "/" {
				break
			}
		}
	}
	return max(least, 0), nil
}

func NeverRefused(bytes int64) error {
	if err := neverLimited(); err != nil {
		return err
	}
	const policy, strict = "/proc/sys/vm/overcommit_memory", 2
	text, err := os.ReadFile(policy)
	if err != nil {
		return err
	}
	set, err := count(text)
	if err != nil {
		return fmt.Errorf("%s: %w", policy, err)
	}
	if set == strict {
		return fmt.Errorf("the system refuses memory it hasn't got (%s is %d)", policy, strict)
	}
	if err := guessesByWhole(); err != nil {
		return err
	}
	var whole int64
	for _, name := range []string{"MemTotal:", "SwapTotal:"} {
		kilobytes, err := entry("/proc/meminfo", name)
		if err != nil {
			return err
		}
		whole += kilobytes * 1024
	}
	if whole < bytes {
		return fmt.Errorf("the system has %d bytes of memory in all", whole)
	}
	return nil
}

func guessesByWhole() error {
	var system syscall.Utsname
	if err := syscall.Uname(&system); err != nil {
		return fmt.Errorf("the system's release can't be read: %w", err)
	}
	var release []byte
	for _, c := range system.Release {
		if c == 0 {
			break
		}
		release = append(release, byte(c))
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(release), "%d.%d", &major, &minor); err != nil {
		return fmt.Errorf("the system's release %q isn't a version: %w", release, err)
	}
	if major < 5 || major == 5 && minor < 2 {
		return fmt.Errorf("Linux before 5.2, here %s, refuses memory when little is free", release)
	}
	return nil
}

func (f memoryFiles) left(folder string) (left int64, limited bool, err error) {
	text, err := os.ReadFile(path.Join(folder, f.limit))
	if errors.Is(err, fs.ErrNotExist) || err == nil && strings.TrimSpace(string(text)) == "max" {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	limit, err := count(text)
	if err != nil {
		return 0, false, fmt.Errorf("%s/%s: %w", folder, f.limit, err)
	}
	if text, err = os.ReadFile(path.Join(folder, f.used)); err != nil {
		return 0, false, err
	}
	used, err := count(text)
	if err != nil {
		return 0, false, fmt.Errorf("%s/%s: %w", folder, f.used, err)
	}
	cache, err := entry(path.Join(folder, "memory.stat"), f.cache)
	return limit - used + cache, true, err
}

func entry(file, name string) (int64, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(text)) {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == name {
			return count([]byte(fields[1]))
		}
	}
	return 0, fmt.Errorf("%s has no line %s", file, name)
}

func count(text []byte) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64)
}
