package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"proctor/internal/toolpath"
)

const (
	oldestMajor = 2
	oldestMinor = 41
)

var (
	versionPattern = regexp.MustCompile(`^git version ([0-9]+)\.([0-9]+)([^0-9].*)?$`)
	newEnough      sync.Map
)

type VersionError struct {
	Problem string
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("%s, and Proctor needs Git %d.%d or newer; install it in a folder on PATH, before any other git", e.Problem, oldestMajor, oldestMinor)
}

func Program(ctx context.Context) (string, error) {
	return program(&interrupt{ctx: ctx})
}

func program(until *interrupt) (string, error) {
	git, err := toolpath.Look("git")
	if err != nil {
		return "", err
	}
	if _, ok := newEnough.Load(git); ok {
		return git, nil
	}
	cmd := exec.Command(git, "version")
	cmd.Env = cleanEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = until.run(cmd, "version")
	if Stopped(err) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("%s version: %w: %s", git, err, strings.TrimSpace(stderr.String()))
	}
	printed := strings.TrimSpace(stdout.String())
	major, minor, ok := releaseOf(printed)
	switch {
	case !ok:
		return "", &VersionError{Problem: fmt.Sprintf("%s version printed %q, which names no Git version", git, printed)}
	case major < oldestMajor || major == oldestMajor && minor < oldestMinor:
		return "", &VersionError{Problem: fmt.Sprintf("%s is Git %s", git, strings.TrimPrefix(printed, "git version "))}
	}
	newEnough.Store(git, true)
	return git, nil
}

func releaseOf(printed string) (major, minor int, ok bool) {
	m := versionPattern.FindStringSubmatch(printed)
	if m == nil {
		return 0, 0, false
	}
	major, majorErr := strconv.Atoi(m[1])
	minor, minorErr := strconv.Atoi(m[2])
	return major, minor, majorErr == nil && minorErr == nil
}

func programFor(until *interrupt, command string) (string, error) {
	git, err := program(until)
	if _, old := errors.AsType[*VersionError](err); err == nil || old || Stopped(err) {
		return git, err
	}
	return "", fmt.Errorf("git %s: %w", command, err)
}
