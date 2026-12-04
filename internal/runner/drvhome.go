package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func CleanHomeCache() (string, error) {
	root, err := HomeCacheDir()
	if err != nil {
		return "", err
	}
	homes, err := filepath.Glob(filepath.Join(root, "*", "home-*"))
	if err != nil {
		return root, err
	}
	for _, h := range homes {
		removeState(h)
		if _, err := os.Lstat(h); !errors.Is(err, os.ErrNotExist) {
			return root, fmt.Errorf("%s couldn't be removed completely", h)
		}
	}
	return root, nil
}

func KeepSlowestStart(drivers, earlier []DriverInfo) {
	for i := range drivers {
		for _, e := range earlier {
			if e.Name == drivers[i].Name && e.Instance == drivers[i].Instance && e.StartMS > drivers[i].StartMS {
				drivers[i].StartMS = e.StartMS
			}
		}
	}
}
