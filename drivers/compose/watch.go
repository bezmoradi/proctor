package compose

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	WatchArg        = "-container-watch"
	containerPrefix = "proctor-job-"
	dirPrefix       = "proctor-compose-"
	removeAgain     = 2 * time.Second
)

var containerName = regexp.MustCompile(`^` + containerPrefix + `[0-9a-f]{16}$`)

type watcher struct {
	w io.WriteCloser
}

func startWatcher(docker string) (*watcher, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(self, WatchArg, docker)
	cmd.Dir = "/"
	cmd.Env = dockerEnv(docker)
	ownSession(cmd)
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = cmd.Process.Release()
	return &watcher{w: w}, nil
}

func jobDir(name string) string {
	return filepath.Join(os.TempDir(), dirPrefix+strings.TrimPrefix(name, containerPrefix))
}

func (w *watcher) add(name string) error {
	_, err := io.WriteString(w.w, name+"\n")
	return err
}

func (w *watcher) close() {
	_ = w.w.Close()
}

func (d *Driver) watch(name string) error {
	d.watchMu.Lock()
	defer d.watchMu.Unlock()
	if d.watcher == nil {
		w, err := startWatcher(d.docker)
		if err != nil {
			return err
		}
		d.watcher = w
	}
	return d.watcher.add(name)
}

func Watch(docker string) int {
	if !filepath.IsAbs(docker) || !slices.Contains(dockerPrograms, docker) {
		return 2
	}
	ignoreSignals()
	var names []string
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if containerName.MatchString(sc.Text()) {
			names = append(names, sc.Text())
		}
	}
	if len(names) == 0 {
		return 0
	}
	remove := func() {
		cmd := exec.Command(docker, append([]string{"rm", "--force"}, names...)...)
		cmd.Dir = "/"
		cmd.Env = dockerEnv(docker)
		_ = cmd.Run()
	}
	remove()
	for _, name := range names {
		_ = os.RemoveAll(jobDir(name))
	}
	time.Sleep(removeAgain)
	remove()
	return 0
}
