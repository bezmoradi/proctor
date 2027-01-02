package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
)

const homeCacheFolder = "driver-homes"

type DriverHomes struct {
	mu    sync.Mutex
	keep  bool
	tmp   string
	homes map[string]string
}

func NewDriverHomes(keep bool) *DriverHomes {
	return &DriverHomes{keep: keep, homes: map[string]string{}}
}

func HomeCacheDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "proctor", homeCacheFolder), nil
}

func (d *DriverHomes) home(name, image, repo string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := name + "\x00" + image + "\x00" + repo
	if p, ok := d.homes[key]; ok {
		return p, nil
	}
	var p string
	if d.keep && image != "" {
		root, err := HomeCacheDir()
		if err != nil {
			return "", fmt.Errorf("cannot find this user's cache folder: %v", err)
		}
		sum := sha256.Sum256([]byte(key))
		if p, err = keptHome(filepath.Join(root, name+"-"+hex.EncodeToString(sum[:8]))); err != nil {
			return "", err
		}
	} else {
		if d.tmp == "" {
			tmp, err := os.MkdirTemp("", "proctor-driver-homes-")
			if err != nil {
				return "", err
			}
			d.tmp = tmp
		}
		p = filepath.Join(d.tmp, fmt.Sprintf("%d", len(d.homes)))
		if err := os.Mkdir(p, 0o700); err != nil {
			return "", err
		}
	}
	d.homes[key] = p
	return p, nil
}

func keptHome(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	if found, _ := filepath.Glob(filepath.Join(dir, "home-*")); len(found) > 0 {
		sort.Strings(found)
		return found[0], nil
	}
	if _, err := os.MkdirTemp(dir, "home-"); err != nil {
		return "", err
	}
	found, err := filepath.Glob(filepath.Join(dir, "home-*"))
	if err != nil || len(found) == 0 {
		return "", fmt.Errorf("cannot make a home folder in %s: %v", dir, err)
	}
	sort.Strings(found)
	return found[0], nil
}

func (d *DriverHomes) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tmp != "" {
		removeState(d.tmp)
		d.tmp = ""
	}
	d.homes = map[string]string{}
}

func CleanHomeCache() (root string, found bool, err error) {
	root, err = HomeCacheDir()
	if err != nil {
		return "", false, fmt.Errorf("cannot find this user's cache folder: %v", err)
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return root, false, nil
	} else if err != nil {
		return root, false, fmt.Errorf("cannot read %s: %v", root, err)
	}
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	if err := os.RemoveAll(root); err != nil {
		return root, true, fmt.Errorf("the drivers' home folders couldn't all be removed: %v; remove what is left of %s by hand", err, root)
	}
	return root, true, nil
}

func WithCheck(drivers, checked []DriverInfo) []DriverInfo {
	for _, c := range checked {
		at := slices.IndexFunc(drivers, func(d DriverInfo) bool { return d.Name == c.Name })
		if at < 0 {
			if len(c.Restarts) > 0 || len(c.ShutdownProblems) > 0 {
				drivers = append(drivers, c)
			}
			continue
		}
		d := &drivers[at]
		d.StartMS = max(d.StartMS, c.StartMS)
		d.Restarts = append(slices.Clone(c.Restarts), d.Restarts...)
		for _, problem := range c.ShutdownProblems {
			if !slices.Contains(d.ShutdownProblems, problem) {
				d.ShutdownProblems = append(d.ShutdownProblems, problem)
			}
		}
	}
	return drivers
}
