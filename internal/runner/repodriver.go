package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
	"proctor/internal/toolpath"
)

const (
	OriginCommand = "command"
	OriginImage   = "image"

	WatchArg        = "-proctor-driver-watch"
	containerPrefix = "proctor-driver-"
	containerHome   = "/proctor-home"
	containerTmp    = "/tmp"
	containerRepo   = "/repo"
	pullTimeout     = 15 * time.Minute
	dockerTimeout   = 30 * time.Second
	removeAgain     = 2 * time.Second
	ImageCloseGrace = 10 * time.Second
)

var (
	containerName = regexp.MustCompile(`^` + containerPrefix + `[0-9a-f]{16}$`)
	dockerEnvKeys = append([]string{"PATH", "HOME"}, model.DockerClientEnv...)

	DriverEnvNames = append([]string{"PATH", "HOME", "TMPDIR"}, model.DockerClientEnv...)
)

func dockerEnv() []string {
	var env []string
	for _, k := range dockerEnvKeys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func findDocker() (string, error) {
	p, err := toolpath.Look("docker")
	var fe *toolpath.FencedError
	switch {
	case errors.As(err, &fe):
		return "", err
	case err != nil:
		return "", errors.New("docker isn't on PATH; a repository driver with an image runs in a Docker container, so install Docker or run without --drivers-in-images")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return abs, nil
}

func dockerOutput(interrupted context.Context, docker string, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(interrupted, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = dockerEnv()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if interrupted.Err() != nil {
			return nil, fmt.Errorf("docker %s was interrupted", args[0])
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("docker %s didn't finish within %s", args[0], duration.Format(timeout))
		}
		if msg == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%v: %s", err, msg)
	}
	return out.Bytes(), nil
}

func ensureImage(ctx context.Context, docker, image string) (string, error) {
	inspect := func() ([]byte, error) {
		return dockerOutput(ctx, docker, dockerTimeout, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}{{if .Variant}}/{{.Variant}}{{end}}", image)
	}
	out, err := inspect()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("looking for %s: %w", image, err)
		}
		if _, err := dockerOutput(ctx, docker, pullTimeout, "pull", "--quiet", image); err != nil {
			return "", fmt.Errorf("cannot pull %s: %v", image, err)
		}
		if out, err = inspect(); err != nil {
			return "", fmt.Errorf("cannot inspect %s after pulling it: %v", image, err)
		}
	}
	return strings.TrimSpace(string(out)), nil
}

func exampleImage(name string, command []string) string {
	program := ""
	if len(command) > 0 {
		program = filepath.Base(command[0])
	}
	tag := ""
	switch {
	case program == "go":
		if v := goLine.FindStringSubmatch(runtime.Version()); v != nil {
			tag = "golang:" + v[1]
		} else {
			tag = "golang:<version>"
		}
	case strings.HasPrefix(program, "python"):
		tag = "python:3.13-slim"
	case program == "node" || program == "nodejs":
		tag = "node:24-slim"
	}
	if tag == "" {
		return fmt.Sprintf("an image that holds what %s needs to run: write image: <name>:<tag>, then run proctor drivers pin %s, which pins it by digest", strings.Join(command, " "), name)
	}
	return fmt.Sprintf("an image, such as image: %s, then run proctor drivers pin %s, which pins it by digest", tag, name)
}

func NoImageProblem(name string, command []string) string {
	return fmt.Sprintf("drivers.%s has no image, and --drivers-in-images runs each repository driver in its image. Either give it %s; or run without --drivers-in-images: then its command runs on this machine, and in an authoritative run the base commit's command runs on the CI machine, with a new HOME and TMPDIR", name, exampleImage(name, command))
}

var goLine = regexp.MustCompile(`^go(\d+\.\d+)`)

func resolveRepoHost(ctx context.Context, name string, dc model.DriverConfig, opt Options, probs *problems) *host {
	h := &host{name: name, repo: true, command: dc.Command, image: dc.Image, declared: dc.Operations, shared: opt.Scans.of(name)}
	h.rel = model.DriverFolder(opt.ProtectedRoot, name)
	h.folder = opt.DriverFolders[name]
	if h.folder == "" && !opt.Authoritative && opt.RepoDir != "" && opt.ProtectedRoot != "" {
		h.folder = filepath.Join(opt.RepoDir, filepath.FromSlash(h.rel))
	}
	if opt.Authoritative {
		h.commit = opt.DriverCommit
	}
	inImage := dc.Image != "" && (opt.Authoritative || opt.InImages || dc.Command == nil)
	if !inImage && opt.InImages {
		probs.add(ExitInvalid, "INT-12: %s", NoImageProblem(name, dc.Command))
		return nil
	}
	folder := ""
	if dc.Command != nil {
		if h.folder == "" {
			probs.add(ExitError, "driver %s: this command has no repository to find the driver's folder %s in", name, h.rel)
			return nil
		}
		fi, err := os.Stat(h.folder)
		switch {
		case err == nil && fi.IsDir():
			folder = h.folder
		case !inImage || !errors.Is(err, fs.ErrNotExist):
			probs.add(ExitError, "driver %s: its folder %s doesn't exist or isn't a folder; command runs there, so keep the driver's source in %s/", name, h.rel, h.rel)
			return nil
		}
	}
	h.folder = folder
	if !inImage {
		h.origin = OriginCommand
		prog, err := hostProgram(h.folder, dc.Command[0])
		if err != nil {
			probs.add(ExitInvalid, "driver %s: its command's program: %v", name, err)
			return nil
		}
		h.hostProg = prog
		if opt.Authoritative && !h.makeState(opt, probs) {
			return nil
		}
		return h
	}
	h.origin = OriginImage
	docker, err := findDocker()
	if err != nil {
		probs.add(lookupExit(err), "driver %s: %v", name, err)
		return nil
	}
	h.docker = docker
	platform, err := ensureImage(ctx, docker, dc.Image)
	if err != nil {
		probs.add(ExitError, "driver %s: %v", name, err)
		return nil
	}
	h.platform = platform
	if !h.makeState(opt, probs) {
		return nil
	}
	return h
}

func hostProgram(folder, program string) (string, error) {
	if strings.Contains(program, "/") {
		return filepath.Join(folder, filepath.FromSlash(program)), nil
	}
	p, err := toolpath.Look(program)
	var fe *toolpath.FencedError
	switch {
	case errors.As(err, &fe):
		return "", err
	case err != nil:
		return "", nil
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs, nil
	}
	return p, nil
}

func lookupExit(err error) int {
	if _, ok := errors.AsType[*toolpath.FencedError](err); ok {
		return ExitInvalid
	}
	return ExitError
}

func (h *host) makeState(opt Options, probs *problems) bool {
	state, err := os.MkdirTemp("", "proctor-driver-")
	if err != nil {
		probs.add(ExitError, "driver %s: cannot make its temporary folder under TMPDIR: %v", h.name, err)
		return false
	}
	h.tmp = state
	if err := os.Mkdir(filepath.Join(state, "tmp"), 0o700); err != nil {
		probs.add(ExitError, "driver %s: cannot make its temporary folder under %s: %v", h.name, state, err)
		sayIfLeft(state, os.RemoveAll(state))
		h.tmp = ""
		return false
	}
	homes := opt.Homes
	if homes == nil || opt.Authoritative && homes.keep {
		homes = NewDriverHomes(false)
		h.ownHomes = homes
	}
	home, err := homes.home(h.name, h.image, opt.RepoDir)
	if err != nil {
		probs.add(ExitError, "driver %s: cannot make its home folder: %v", h.name, err)
		h.ownHomes.Close()
		sayIfLeft(state, os.RemoveAll(state))
		h.tmp, h.ownHomes = "", nil
		return false
	}
	h.home = home
	return true
}

func hostCommandEnv(home, tmp string) []string {
	var env []string
	for _, k := range DriverEnvNames {
		v, ok := os.LookupEnv(k)
		switch {
		case k == "HOME" && home != "":
			v, ok = home, true
		case k == "TMPDIR" && tmp != "":
			v, ok = tmp, true
		}
		if ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func (h *host) startProcess(ctx context.Context) (*protocol.Client, error) {
	if h.origin == OriginCommand {
		tmp := ""
		if h.tmp != "" {
			tmp = filepath.Join(h.tmp, "tmp")
		}
		prog := h.command[0]
		if !strings.Contains(prog, "/") && h.hostProg != "" {
			prog = h.hostProg
		}
		return protocol.StartIn(ctx, h.folder, prog, h.command[1:], hostCommandEnv(h.home, tmp))
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	for _, p := range []string{h.home, h.tmp, h.folder} {
		if strings.ContainsAny(p, ",\"") {
			return nil, fmt.Errorf("docker can't mount %q, since its --mount takes no comma or quote in a path; use a checkout and a TMPDIR without one", p)
		}
	}
	h.container = containerPrefix + hex.EncodeToString(b)
	if err := watchContainer(h.docker, h.container); err != nil {
		return nil, fmt.Errorf("cannot start the process that removes the driver's container if proctor is killed: %v", err)
	}
	c, err := protocol.StartIn(ctx, "", h.docker, h.containerArgs(), dockerEnv())
	if err == nil {
		c.SetCloseGrace(ImageCloseGrace)
	}
	return c, err
}

func (h *host) containerArgs() []string {
	args := []string{"run", "-i", "--pull", "never", "--name", h.container, "--label", "proctor.driver=" + h.name,
		"--network", "host", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--init"}
	if user := containerUser(); user != "" {
		args = append(args, "--user", user)
	}
	args = append(args,
		"--mount", "type=bind,src="+h.home+",dst="+containerHome,
		"--mount", "type=bind,src="+filepath.Join(h.tmp, "tmp")+",dst="+containerTmp,
		"--env", "HOME="+containerHome, "--env", "TMPDIR="+containerTmp)
	if h.folder != "" {
		dst := containerRepo + "/" + h.rel
		args = append(args, "--mount", "type=bind,src="+h.folder+",dst="+dst+",readonly", "--workdir", dst)
	}
	args = append(args, h.image)
	return append(args, h.command...)
}

func (h *host) removeContainer() {
	if h.container == "" {
		return
	}
	_, _ = dockerOutput(context.Background(), h.docker, dockerTimeout, "rm", "--force", "--volumes", h.container)
	h.container = ""
}

func (h *host) where() string {
	if h.origin == OriginImage {
		return "image " + h.image
	}
	return "command " + strings.Join(h.command, " ")
}

func (h *host) removeTemporary() {
	if h.tmp != "" {
		removeState(h.tmp)
		h.tmp = ""
	}
	if h.ownHomes != nil {
		h.ownHomes.Close()
		h.ownHomes = nil
	}
}

var watcher struct {
	once sync.Once
	mu   sync.Mutex
	w    io.WriteCloser
	err  error
}

func watchContainer(docker, name string) error {
	watcher.once.Do(func() {
		if len(os.Args) > 1 && os.Args[1] == WatchArg {
			watcher.err = fmt.Errorf("this program was started as Proctor's container watcher (%s), so it starts no watcher of its own", WatchArg)
			return
		}
		self, err := os.Executable()
		if err != nil {
			watcher.err = err
			return
		}
		cmd := exec.Command(self, WatchArg, docker)
		cmd.Dir = "/"
		cmd.Env = dockerEnv()
		ownSession(cmd)
		w, err := cmd.StdinPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			watcher.err = err
			return
		}
		_ = cmd.Process.Release()
		watcher.w = w
	})
	if watcher.err != nil {
		return watcher.err
	}
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	_, err := io.WriteString(watcher.w, name+"\n")
	return err
}

func Watch(args []string) int {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return 2
	}
	docker := args[0]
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
		cmd := exec.Command(docker, append([]string{"rm", "--force", "--volumes"}, names...)...)
		cmd.Dir = "/"
		cmd.Env = dockerEnv()
		_ = cmd.Run()
	}
	remove()
	time.Sleep(removeAgain)
	remove()
	return 0
}

func ignoreSignals() {
	signal.Ignore(os.Interrupt)
	ignoreUnixSignals()
}

func removeState(dir string) {
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	sayIfLeft(dir, os.RemoveAll(dir))
}

func sayIfLeft(dir string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor: the temporary folder %s couldn't be removed (%v); remove it by hand\n", dir, err)
	}
}

func CheckDriver(ctx context.Context, cfg *model.Config, name string, opt Options) (DriverInfo, error) {
	sess, err := openOne(ctx, cfg, name, opt)
	if err != nil {
		return DriverInfo{}, err
	}
	sess.close()
	return sess.infos()[0], nil
}
