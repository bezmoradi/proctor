package browser

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	KeeperArg     = "-profile-keeper"
	profilePrefix = "proctor-browser-profile-"
	keeperSettle  = 200 * time.Millisecond
	keeperLimit   = 10 * time.Second
	removePause   = 20 * time.Millisecond
)

type profile struct {
	dir  string
	keep *os.File
	once sync.Once
}

func newProfile() (*profile, error) {
	if len(os.Args) > 1 && os.Args[1] == KeeperArg {
		return nil, &lastingError{fmt.Sprintf("this program was started as the browser driver's profile keeper (%s), so it starts no browser and no keeper of its own: a program that uses the browser driver must call KeepProfile first in main when its first argument is %s, as proctor-driver-browser does", KeeperArg, KeeperArg)}
	}
	dir, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		return nil, fmt.Errorf("the browser driver can't make a profile folder for the browser in TMPDIR: %v", err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, fmt.Errorf("the browser driver can't make a profile folder for the browser in TMPDIR: %v", err)
	}
	keep, err := startKeeper(dir)
	if err != nil {
		return nil, fmt.Errorf("the browser driver can't start the keeper that removes the browser's profile folder if the driver ends: %v", errors.Join(err, os.RemoveAll(dir)))
	}
	return &profile{dir: dir, keep: keep}, nil
}

func startKeeper(dir string) (*os.File, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("the driver can't find its own program: %v", err)
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := &exec.Cmd{Path: exe, Args: []string{exe, KeeperArg, dir}, Dir: "/", Env: []string{}, Stdin: rd}
	detach(cmd)
	err = cmd.Start()
	_ = rd.Close()
	if err != nil {
		_ = wr.Close()
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	return wr, nil
}

func (p *profile) remove(by time.Time) {
	for {
		err := os.RemoveAll(p.dir)
		if err == nil {
			break
		}
		if !time.Now().Before(by) {
			fmt.Fprintf(os.Stderr, "browser: the profile folder %s couldn't be removed: %v; its keeper goes on trying for %s\n", p.dir, err, duration.Format(keeperLimit))
			break
		}
		time.Sleep(removePause)
	}
	p.once.Do(func() { _ = p.keep.Close() })
}

func KeepProfile(dir string) int {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !strings.HasPrefix(filepath.Base(dir), profilePrefix) {
		fmt.Fprintf(os.Stderr, "%s takes the absolute path of a %s* folder, which it removes once its standard input closes\n", KeeperArg, profilePrefix)
		return 2
	}
	ignoreSignals()
	_, _ = io.Copy(io.Discard, os.Stdin)
	deadline := time.Now().Add(keeperLimit)
	for {
		_ = os.RemoveAll(dir)
		time.Sleep(keeperSettle)
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) || !time.Now().Before(deadline) {
			return 0
		}
	}
}
