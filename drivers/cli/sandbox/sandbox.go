package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	Program       = "proctor-sandbox"
	NamePrefix    = "proctor-sandbox-"
	DefaultMemory = "2g"
	DefaultPids   = 512
	MinPids       = 16
	MaxPids       = 65536
	MaxTmpfs      = 8
	ContainerHome = "/tmp"
	terminalVar   = "TERM"
	NoConfig      = "/proctor-sandbox-no-docker-config"
	DockerPath    = "/usr/bin:/bin:/usr/sbin:/sbin"
	DefaultSocket = "/var/run/docker.sock"
)

var socketFolders = []string{"/", "/run", "/var/run", "/var", "/var/lib/docker", "/run/host-services", "/run/user"}

var DockerPrograms = []string{
	"/usr/bin/docker",
	"/usr/local/bin/docker",
	"/opt/homebrew/bin/docker",
	"/Applications/Docker.app/Contents/Resources/bin/docker",
}

var (
	imageRef    = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._/:-]{0,254}@)?sha256:[0-9a-f]{64}$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	memorySize  = regexp.MustCompile(`^[1-9][0-9]{0,5}[mg]$`)
	tmpfsSize   = regexp.MustCompile(`^[1-9][0-9]{0,8}[kmg]$`)
	reservedEnv = []string{"HOME", "TMPDIR"}
	hostEnv     = []string{"DOCKER_", "LD_", "DYLD_"}
)

type Spec struct {
	Image  string
	RO     []string
	RW     []string
	Tmpfs  []Tmpfs
	Env    []string
	Memory string
	Pids   int
}

type Tmpfs struct {
	Path string
	Size string
}

func Parse(args []string) (Spec, []string, error) {
	s := Spec{Memory: DefaultMemory, Pids: DefaultPids}
	var msgs []string
	bad := func(format string, a ...any) {
		msgs = append(msgs, fmt.Sprintf(format, a...))
	}
	seen := map[string]bool{}
	var rest []string
	ended := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest, ended = args[i+1:], true
			break
		}
		switch a {
		case "--image", "--ro", "--rw", "--tmpfs", "--env", "--memory", "--pids":
		default:
			if strings.HasPrefix(a, "-") {
				bad("unknown option %q: %s takes only --image, --ro, --rw, --tmpfs, --env, --memory and --pids, so no Docker option, such as --privileged, --network or --volume, can be given", a, Program)
			} else {
				bad("%q comes before --; end the options with -- and give the program after it", a)
			}
			continue
		}
		if i+1 >= len(args) || args[i+1] == "--" {
			bad("%s needs a value", a)
			continue
		}
		i++
		v := args[i]
		switch a {
		case "--image", "--memory", "--pids":
			if seen[a] {
				bad("%s is given twice", a)
				continue
			}
			seen[a] = true
		}
		switch a {
		case "--image":
			if !imageRef.MatchString(v) {
				bad("--image %q must be pinned by digest, as name@sha256:<64 hex digits>, or be an image ID, sha256:<64 hex digits>", v)
			}
			s.Image = v
		case "--ro":
			s.RO = append(s.RO, v)
		case "--rw":
			s.RW = append(s.RW, v)
		case "--tmpfs":
			p, size, found := strings.Cut(v, ":")
			if !found || !tmpfsSize.MatchString(size) {
				bad("--tmpfs %q must be PATH:SIZE, the size a whole number of kilobytes, megabytes or gigabytes, such as /data:1m or /data:64k", v)
				continue
			}
			s.Tmpfs = append(s.Tmpfs, Tmpfs{Path: p, Size: size})
		case "--env":
			s.Env = append(s.Env, v)
		case "--memory":
			if !memorySize.MatchString(v) {
				bad("--memory %q must be a whole number of megabytes or gigabytes, such as 512m or 2g", v)
			}
			s.Memory = v
		case "--pids":
			n, err := strconv.Atoi(v)
			if err != nil || n < MinPids || n > MaxPids {
				bad("--pids %q must be a whole number from %d to %d", v, MinPids, MaxPids)
			}
			s.Pids = n
		}
	}
	if !ended {
		bad("the options must end with --, followed by the program to run and its arguments")
	}
	if s.Image == "" && !seen["--image"] {
		bad("--image is required: the image, pinned by digest, the program runs in")
	}
	msgs = append(msgs, s.checkPaths()...)
	msgs = append(msgs, s.checkTmpfs()...)
	msgs = append(msgs, s.checkEnv()...)
	if len(msgs) > 0 {
		return Spec{}, nil, errors.New(strings.Join(msgs, "; "))
	}
	return s, rest, nil
}

func (s Spec) checkPaths() []string {
	var msgs []string
	all := map[string]string{}
	check := func(flag, p string) {
		switch {
		case strings.ContainsFunc(p, unicode.IsControl) || strings.ContainsAny(p, ",\"\\"):
			msgs = append(msgs, fmt.Sprintf("%s %q can't hold a comma, a quote, a backslash or a control character", flag, p))
		case !filepath.IsAbs(p) || filepath.Clean(p) != p:
			msgs = append(msgs, fmt.Sprintf("%s %q must be a clean absolute path", flag, p))
		case p == "/":
			msgs = append(msgs, fmt.Sprintf("%s / would give the container the whole host, Docker's socket included", flag))
		case all[p] != "":
			msgs = append(msgs, fmt.Sprintf("%s %s is also given with %s", flag, p, all[p]))
		default:
			all[p] = flag
		}
	}
	for _, p := range s.RO {
		check("--ro", p)
	}
	for _, p := range s.RW {
		check("--rw", p)
	}
	for _, w := range s.RW {
		for p, flag := range all {
			if p != w && Within(p, w) {
				msgs = append(msgs, fmt.Sprintf("%s %s is inside --rw %s, where a command could replace it with a symbolic link before it is mounted; give folders that don't nest in a writable one", flag, p, w))
			}
		}
	}
	slices.Sort(msgs)
	return msgs
}

func (s Spec) checkTmpfs() []string {
	var msgs []string
	if len(s.Tmpfs) > MaxTmpfs {
		msgs = append(msgs, fmt.Sprintf("--tmpfs is given %d times; at most %d are allowed", len(s.Tmpfs), MaxTmpfs))
	}
	memory := sizeBytes(s.Memory)
	seen := map[string]bool{}
	for _, t := range s.Tmpfs {
		p := t.Path
		switch {
		case strings.ContainsFunc(p, unicode.IsControl) || strings.ContainsAny(p, ",\"\\:"):
			msgs = append(msgs, fmt.Sprintf("--tmpfs %q can't hold a comma, a colon, a quote, a backslash or a control character", p))
		case !filepath.IsAbs(p) || filepath.Clean(p) != p:
			msgs = append(msgs, fmt.Sprintf("--tmpfs %q must be a clean absolute path", p))
		case p == "/":
			msgs = append(msgs, "--tmpfs / would replace the container's whole root; give a folder of its own")
		case p == ContainerHome:
			msgs = append(msgs, fmt.Sprintf("--tmpfs %s would replace the container's private %s, which is already in memory; give a folder of its own", p, ContainerHome))
		case seen[p]:
			msgs = append(msgs, fmt.Sprintf("--tmpfs %s is given twice", p))
		case memory > 0 && sizeBytes(t.Size) > memory:
			msgs = append(msgs, fmt.Sprintf("--tmpfs %s:%s is larger than --memory %s, which its files count against", p, t.Size, s.Memory))
		}
		seen[p] = true
		for _, m := range append(slices.Clone(s.RO), s.RW...) {
			if Within(p, m) || Within(m, p) {
				msgs = append(msgs, fmt.Sprintf("--tmpfs %s overlaps the mounted %s; give a folder that neither holds nor is inside one given with --ro or --rw", p, m))
			}
		}
	}
	slices.Sort(msgs)
	return msgs
}

func sizeBytes(size string) int64 {
	if size == "" {
		return 0
	}
	n, err := strconv.ParseInt(size[:len(size)-1], 10, 64)
	if err != nil {
		return 0
	}
	switch size[len(size)-1] {
	case 'k':
		return n << 10
	case 'm':
		return n << 20
	case 'g':
		return n << 30
	}
	return 0
}

func (s Spec) checkEnv() []string {
	var msgs []string
	seen := map[string]bool{}
	for _, n := range s.Env {
		switch {
		case !envName.MatchString(n):
			msgs = append(msgs, fmt.Sprintf("--env %q isn't a variable name; give the name only, and the value comes from the environment", n))
		case slices.Contains(reservedEnv, n):
			msgs = append(msgs, fmt.Sprintf("--env %s is set by %s itself: HOME is %s and TMPDIR the first --rw folder, or %s without one", n, Program, ContainerHome, ContainerHome))
		case hostPrefix(n) != "":
			msgs = append(msgs, fmt.Sprintf("--env %s can't be passed: a %s variable would change how docker or the host's loader runs, on the host", n, hostPrefix(n)))
		case seen[n]:
			msgs = append(msgs, fmt.Sprintf("--env %s is given twice", n))
		}
		seen[n] = true
	}
	return msgs
}

func hostPrefix(name string) string {
	for _, p := range hostEnv {
		if strings.HasPrefix(name, p) {
			return p + "*"
		}
	}
	return ""
}

func LoaderName(name string) bool {
	return strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_")
}

func DockerSocketPath(p string) bool {
	p = path.Clean(p)
	base := path.Base(p)
	switch {
	case base == "docker.sock", base == "docker.proxy.sock", strings.HasSuffix(base, ".sock") && strings.Contains(base, "docker"):
		return true
	case slices.Contains(socketFolders, p), strings.HasPrefix(p, "/var/lib/docker/"), strings.HasPrefix(p, "/run/user/"):
		return true
	}
	return false
}

func socketPlaces() []string {
	paths := []string{DefaultSocket, fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid())}
	if h, err := os.UserHomeDir(); err == nil && filepath.IsAbs(h) {
		paths = append(paths, filepath.Join(h, ".docker", "run", "docker.sock"), filepath.Join(h, ".docker", "desktop", "docker.sock"))
	}
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, p := range paths {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			add(filepath.Join(dir, filepath.Base(p)))
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			add(real)
		}
	}
	return out
}

func Within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

func (s Spec) Check() error {
	var msgs []string
	sockets := socketPlaces()
	check := func(flag, p string) {
		if DockerSocketPath(p) {
			msgs = append(msgs, fmt.Sprintf("%s %s is named as Docker's socket, or a folder that holds one or is in such a folder, so a command could reach Docker, which controls this machine; mount a folder that holds no socket", flag, p))
			return
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			msgs = append(msgs, fmt.Sprintf("%s %s can't be read: %v", flag, p, unwrap(err)))
			return
		}
		if real != p {
			msgs = append(msgs, fmt.Sprintf("%s %s has a symbolic link on its path (it leads to %s); give the path without links, such as from pwd -P", flag, p, real))
			return
		}
		fi, err := os.Lstat(p)
		switch {
		case err != nil:
			msgs = append(msgs, fmt.Sprintf("%s %s can't be read: %v", flag, p, unwrap(err)))
		case !fi.IsDir() && !fi.Mode().IsRegular():
			msgs = append(msgs, fmt.Sprintf("%s %s is neither a folder nor a regular file, such as a socket or a device, which the container mustn't reach", flag, p))
		default:
			for _, sock := range sockets {
				if Within(sock, p) {
					msgs = append(msgs, fmt.Sprintf("%s %s holds %s, where a Docker client of this user finds a socket, or would once a daemon serves one, so a command could reach Docker, which controls this machine; mount a folder that holds no socket", flag, p, sock))
					break
				}
			}
		}
	}
	for _, p := range s.RO {
		check("--ro", p)
	}
	for _, p := range s.RW {
		check("--rw", p)
	}
	if len(msgs) > 0 {
		return errors.New(strings.Join(msgs, "; "))
	}
	return nil
}

func unwrap(err error) error {
	if pe, ok := errors.AsType[*os.PathError](err); ok {
		return pe.Err
	}
	return err
}

func (s Spec) folders() []string {
	var out []string
	for _, p := range append(slices.Clone(s.RO), s.RW...) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

func (s Spec) WorkDir(cwd string) (string, error) {
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", fmt.Errorf("the current folder %s can't be read: %v", cwd, unwrap(err))
	}
	for _, p := range s.folders() {
		if Within(real, p) {
			return real, nil
		}
	}
	return "", fmt.Errorf("the current folder %s isn't inside a folder given with --ro or --rw, so the program couldn't start there", real)
}

func (s Spec) TempDir() string {
	for _, w := range s.RW {
		if fi, err := os.Stat(w); err == nil && fi.IsDir() {
			return w
		}
	}
	return ContainerHome
}

func (s Spec) DockerArgs(name string, uid, gid int, workdir, tmpdir string, tty bool, command []string) []string {
	args := []string{
		"run", "--rm", "-i", "--pull", "never", "--name", name,
		"--network", "none", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "--init",
		"--pids-limit", strconv.Itoa(s.Pids), "--memory", s.Memory, "--memory-swap", s.Memory,
		"--tmpfs", ContainerHome + ":rw,exec,nosuid,nodev,size=" + s.Memory,
		"--env", "HOME=" + ContainerHome, "--env", "TMPDIR=" + tmpdir,
	}
	if tty {
		args = append(args, "-t")
	}
	for _, p := range s.RO {
		args = append(args, "--mount", "type=bind,src="+p+",dst="+p+",readonly")
	}
	for _, p := range s.RW {
		args = append(args, "--mount", "type=bind,src="+p+",dst="+p)
	}
	for _, t := range s.Tmpfs {
		args = append(args, "--tmpfs", t.Path+":rw,exec,nosuid,nodev,size="+t.Size)
	}
	for _, n := range s.Passed(tty) {
		args = append(args, "--env", n)
	}
	args = append(args, "--workdir", workdir, "--entrypoint", "", s.Image)
	return append(args, command...)
}

func (s Spec) Passed(tty bool) []string {
	if tty && !slices.Contains(s.Env, terminalVar) {
		return append(slices.Clone(s.Env), terminalVar)
	}
	return s.Env
}

func (s Spec) Describe() string {
	list := func(l []string) string {
		if len(l) == 0 {
			return "none"
		}
		return strings.Join(l, ", ")
	}
	var tmpfs []string
	for _, t := range s.Tmpfs {
		tmpfs = append(tmpfs, t.Path+" ("+t.Size+")")
	}
	return fmt.Sprintf("a Docker container of image %s, removed when the command ends or the sandbox is killed: no network, a read-only root, every capability dropped, no-new-privileges, Proctor's user and group, at most %d processes and %s of memory, a private %s; read-only %s; writable %s; empty folders in memory %s; variables passed by name %s, beside HOME and TMPDIR", s.Image, s.Pids, s.Memory, ContainerHome, list(s.RO), list(s.RW), list(tmpfs), list(s.Env))
}
