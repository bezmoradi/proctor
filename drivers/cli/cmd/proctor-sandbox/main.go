package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"syscall"
	"time"

	"proctor/drivers/cli/sandbox"
)

const (
	watchArg    = "-proctor-sandbox-watch"
	exitProblem = 125
	removeAgain = 2 * time.Second
)

var containerName = regexp.MustCompile(`^` + sandbox.NamePrefix + `[0-9a-f]{16}$`)

func main() {
	if len(os.Args) == 4 && os.Args[1] == watchArg {
		os.Exit(watch(os.Args[2], os.Args[3]))
	}
	fail(run(os.Args[1:]))
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", sandbox.Program, err)
	os.Exit(exitProblem)
}

func run(args []string) error {
	spec, command, err := sandbox.Parse(args)
	if err != nil {
		return fmt.Errorf("%v\nusage: %s --image IMAGE@sha256:DIGEST [--ro PATH]... [--rw PATH]... [--tmpfs PATH:SIZE]... [--env NAME]... [--memory SIZE] [--pids N] -- PROGRAM [ARGS]...", err, sandbox.Program)
	}
	if len(command) == 0 {
		return errors.New("give the program to run after --")
	}
	if err := spec.Check(); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("the current folder can't be read: %v", err)
	}
	workdir, err := spec.WorkDir(cwd)
	if err != nil {
		return err
	}
	docker, err := findDocker()
	if err != nil {
		return err
	}
	name, err := newName()
	if err != nil {
		return err
	}
	tty := isTerminal(0)
	env := dockerEnv()
	for _, n := range spec.Passed(tty) {
		if v, ok := os.LookupEnv(n); ok {
			env = append(env, n+"="+v)
		}
	}
	keep, err := startWatcher(docker, name)
	if err != nil {
		return fmt.Errorf("couldn't start the process that removes the container if this one is killed: %v", err)
	}
	argv := append([]string{"docker"}, spec.DockerArgs(name, os.Getuid(), os.Getgid(), workdir, spec.TempDir(), tty, command)...)
	err = syscall.Exec(docker, argv, env)
	_ = syscall.Close(keep)
	return fmt.Errorf("couldn't run %s: %v", docker, err)
}

func dockerEnv() []string {
	return []string{"PATH=" + sandbox.DockerPath, "DOCKER_CONFIG=" + sandbox.NoConfig}
}

func findDocker() (string, error) {
	for _, p := range sandbox.DockerPrograms {
		fi, err := os.Stat(p)
		if err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("found no docker program at %v; it isn't looked up on PATH, which a command's variables can change", sandbox.DockerPrograms)
}

func newName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("couldn't make a container name: %v", err)
	}
	return sandbox.NamePrefix + hex.EncodeToString(b), nil
}

func startWatcher(docker, name string) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer wr.Close()
	cmd := &exec.Cmd{Path: self, Args: []string{sandbox.Program, watchArg, docker, name}, Dir: "/", Env: dockerEnv(), Stdin: rd}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = rd.Close()
	if err != nil {
		return 0, err
	}
	_ = cmd.Process.Release()
	return syscall.Dup(int(wr.Fd()))
}

func watch(docker, name string) int {
	if !slices.Contains(sandbox.DockerPrograms, docker) || !containerName.MatchString(name) {
		return 2
	}
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGPIPE)
	_, _ = io.Copy(io.Discard, os.Stdin)
	remove(docker, name)
	time.Sleep(removeAgain)
	remove(docker, name)
	return 0
}

func remove(docker, name string) {
	cmd := exec.Command(docker, "rm", "--force", name)
	cmd.Dir = "/"
	cmd.Env = dockerEnv()
	_ = cmd.Run()
}
