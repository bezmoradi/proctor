package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	dockerTimeout = 30 * time.Second
	fixedPath     = "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
)

var dockerPrograms = []string{
	"/usr/bin/docker",
	"/usr/local/bin/docker",
	"/opt/homebrew/bin/docker",
	"/Applications/Docker.app/Contents/Resources/bin/docker",
}

func findDocker() (string, error) {
	for _, p := range dockerPrograms {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("docker isn't at any of %s; the compose driver runs docker only from a fixed place, never from PATH, so a program the tested commit built can't stand in for it", strings.Join(dockerPrograms, ", "))
}

func dockerEnv(docker string) []string {
	env := []string{"PATH=" + filepath.Dir(docker) + ":" + fixedPath, "COMPOSE_IGNORE_ORPHANS=true"}
	for _, k := range []string{"HOME", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func (c *connection) composeArgs() []string {
	args := []string{"compose", "--project-name", c.project}
	for _, f := range c.files {
		args = append(args, "--file", f)
	}
	return args
}

func (c *connection) configEnv(docker string) []string {
	env := dockerEnv(docker)
	for _, k := range slices.Sorted(maps.Keys(c.env)) {
		env = append(env, k+"="+c.env[k])
	}
	return env
}

func dockerRun(ctx context.Context, docker string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = env
	cmd.Dir = "/"
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("docker didn't answer in time")
		}
		return nil, errors.New(lastLine(errOut.String(), err.Error()))
	}
	return out.Bytes(), nil
}

func lastLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if s == "" {
		return fallback
	}
	return s
}

func quick(docker string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	_, err := dockerRun(ctx, docker, dockerEnv(docker), args...)
	return err
}
