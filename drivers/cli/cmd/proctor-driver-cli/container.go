package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/dockersocket"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	containerShell = "/bin/sh"
	checkTimeout   = 30 * time.Second
	readyTimeout   = 10 * time.Second

	containerPathMax = 4096
)

var containerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

const checkFunctions = `real() {
  case $1 in /*) ;; *) set -- "./$1" ;; esac
  if [ -h "$1" ]; then r=$(readlink -f "$1" 2>/dev/null) || r=
  else
    r=$(cd -P "${1%/*}/" 2>/dev/null && pwd -P 2>/dev/null)
    case $r in /*) r=${r%/}/${1##*/} ;; esac
  fi
  case $r in /*) printf '%s' "$r" ;; esac
}
found() {
  list=$PATH:
  while [ -n "$list" ]; do
    at=${list%%:*}; at=${at:-.}/$1; list=${list#*:}
    if [ -f "$at" ] && [ -x "$at" ]; then p=$at; return; fi
  done
}
prog() {
  if [ -n "$1" ] && ! cd "$1" 2>/dev/null; then printf 'nodir\000\000\000'; return 1; fi
  p=$2
  case $p in
  /*) ;;
  *) p=; found "$2"
     case $p in /*) ;; *) printf 'notfound\000\000\000'; return 1 ;; esac ;;
  esac
  if [ ! -e "$p" ]; then s=missing; elif [ ! -f "$p" ]; then s=notfile; elif [ ! -x "$p" ]; then s=notexec; else s=ok; fi
  printf '%s\000%s\000' "$s" "$p"; real "$p"; printf '\000'
  [ "$s" = ok ]
}
look() {
  if [ -f "$1" ]; then printf 'file\000'; real "$1"; printf '\000'; elif [ -d "$1" ]; then printf 'dir\000'; real "$1"; printf '\000'; else printf 'none\000\000'; fi
}
`

const (
	programsCheck = checkFunctions + `while [ $# -gt 1 ]; do (prog "$1" "$2"); shift 2; done
`
	filesCheck = checkFunctions + `prog "$2" "$3" || exit 0
pwd -P; printf '\000'
n=$1; shift 3
while [ "$n" -gt 0 ]; do look "$1"; shift; n=$((n-1)); done
`
)

const (
	terminalLaunchScript = `printf '%s %s\n' "$$" "$$"; exec "$@"`

	launchScript = `
trap : HUP INT QUIT ILL TRAP ABRT BUS FPE USR1 SEGV USR2 PIPE ALRM TERM
exec 3>&2 2>/dev/null
(exec ` + containerShell + ` -c 'printf "%s %s\n" "$1" "$$"; shift 2; exec "$@"' proctor-program "$$" "$@" 2>&3 3>&-)
set -- "$1" "$?"
printf '%s%s\n' "$1" "$2"
printf '%s%s\n' "$1" "$2" >&3
`
	exitWithProgram = `exit "$2"`
	keepOutputOpen  = `exec sleep 86400`
)

const (
	killScript        = `kill -"$1" -"$2" 2>/dev/null || kill -"$1" "$2" 2>/dev/null; exit 0`
	killAllScript     = `kill -"$1" "$3" 2>/dev/null; ` + killScript
	programKillScript = `kill -"$1" "$2" 2>/dev/null; exit 0`
)

type containerTarget struct {
	name   string
	socket string
	api    *engine

	mu      sync.Mutex
	info    inspected
	volumes map[string]volume
	keeper  keeper
	late    sync.WaitGroup
}

func (t *containerTarget) id() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info.ID
}

func (t *containerTarget) describe() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.ID == "" {
		return "container " + t.name
	}
	return fmt.Sprintf("container %s (%s)", t.name, shortID(t.info.ID))
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func parseContainer(raw map[string]any, bad func(string, ...any)) *containerTarget {
	t := &containerTarget{}
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		if k != "name" && k != "socket" {
			bad("container: unknown key %q; it has name, the container's name or ID, and socket, Docker's Unix socket", k)
		}
	}
	name, _ := raw["name"].(string)
	socket, _ := raw["socket"].(string)
	switch {
	case name == "":
		bad("container.name is required: the name or ID of the running container the commands run in, such as the one the environment's up script started")
	case !containerNameRE.MatchString(name):
		bad("container.name %q isn't a container name or ID", name)
	}
	switch {
	case socket == "":
		bad("container.socket is required: the path of Docker's Unix socket, such as /var/run/docker.sock; the driver doesn't read DOCKER_HOST or a Docker context")
	case !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || strings.ContainsFunc(socket, unicode.IsControl):
		bad("container.socket %q must be a clean absolute path", socket)
	}
	t.name, t.socket = name, socket
	return t
}

func (d *driver) checkContainerCommands(programs map[string]string) []string {
	var msgs []string
	dirsSeen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(d.commands)) {
		c := d.commands[name]
		at := "policy: commands." + name
		switch p := c.Program; {
		case programs[p] != "":
			msgs = append(msgs, fmt.Sprintf("%s: program %s is a name the binding's programs lists, the file %s on this machine, but the binding runs the commands in %s, where that file isn't what would run: give program its absolute path in the container, or run the commands on this machine through a wrapper, which runs the programs entry's file (%s)", at, p, programs[p], d.target.describe(), connectionRule))
		case strings.HasPrefix(p, "/"), strings.HasPrefix(p, instanceDirRef), !strings.Contains(p, "/"):
		default:
			msgs = append(msgs, fmt.Sprintf("%s: program %s is a path from the repository root, but the binding runs the commands in %s, so program names a file in the container: give its absolute path there, or a name the container's PATH finds (%s)", at, p, d.target.describe(), connectionRule))
		}
		if owner := c.owner(clipolicy.Dir); c.Dir != "" && !strings.HasPrefix(c.Dir, "/") && !strings.HasPrefix(c.Dir, instanceDirRef) && !dirsSeen[owner] {
			dirsSeen[owner] = true
			msgs = append(msgs, fmt.Sprintf("policy: %s: dir %s is a folder in the repository, but the binding runs the commands in %s, so dir names a folder in the container: give its absolute path there, or leave dir out for the container's working folder (%s)", owner, c.Dir, d.target.describe(), connectionRule))
		}
		if c.Network == networkNone {
			msgs = append(msgs, fmt.Sprintf("%s: network: none is enforced only for a command the driver runs on this machine; the binding runs the commands in %s, which has its own network: start that container without network, or run the command on this machine (%s)", at, d.target.describe(), networkRule))
		}
	}
	return msgs
}

func (t *containerTarget) settle(ctx context.Context) (string, bool) {
	info, err := t.api.inspect(ctx, t.name)
	switch {
	case errors.Is(err, errNoContainer):
		return fmt.Sprintf("container %s isn't there; start it before the run, as the environment's up script does, and give its name in the binding's container.name (%s)", t.name, connectionRule), false
	case err != nil:
		return fmt.Sprintf("container %s: %v (%s)", t.name, err, connectionRule), false
	case !info.State.Running:
		return fmt.Sprintf("container %s is %s, not running; the commands run in it with docker exec, so start it before the run (%s)", t.name, info.State.Status, connectionRule), false
	}
	volumes, err := t.api.volumes(ctx, info.Mounts)
	if err != nil {
		return fmt.Sprintf("container %s: %v (%s)", t.name, err, connectionRule), false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.info.ID != "" && t.info.ID != info.ID {
		return fmt.Sprintf("container %s is now %s, not %s, the container the driver became ready with; keep the container in place while Proctor runs (%s)", t.name, shortID(info.ID), shortID(t.info.ID), connectionRule), true
	}
	t.info, t.volumes = info, volumes
	t.keeper.args = []string{containerKeeperArg, t.socket, info.ID}
	return "", false
}

func (t *containerTarget) ended(ctx context.Context) bool {
	info, err := t.api.inspect(ctx, t.id())
	return errors.Is(err, errNoContainer) || (err == nil && !info.State.Running)
}

func (t *containerTarget) current(ctx context.Context) error {
	id := t.id()
	if id == "" {
		return protocol.Errorf(protocol.CauseNotConfigured, "%s isn't ready", t.describe())
	}
	info, err := t.api.inspect(ctx, id)
	switch {
	case errors.Is(err, errNoContainer):
		return protocol.Errorf(protocol.CauseUnreachable, "%s, which the driver became ready with, is gone; keep the container in place while Proctor runs (%s)", t.describe(), connectionRule)
	case err != nil:
		return protocol.Errorf(dockerCause(err, protocol.CauseUnreachable), "%s: %v", t.describe(), err)
	case !info.State.Running:
		return protocol.Errorf(protocol.CauseUnreachable, "%s is %s, not running (%s)", t.describe(), info.State.Status, connectionRule)
	}
	return nil
}

type checkedFile struct {
	there  bool
	folder bool
	real   string
}

type checked struct {
	status string
	path   string
	real   string
	wd     string
	files  []checkedFile
}

func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func splitNUL(b []byte) []string {
	parts := strings.Split(string(b), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func (t *containerTarget) checkPrograms(ctx context.Context, cs []*command) ([]checked, error) {
	args := []string{containerShell, "-c", programsCheck, "proctor-check"}
	for _, c := range cs {
		args = append(args, c.Dir, c.Program)
	}
	out, errOut, code, err := t.api.script(ctx, t.id(), args, nil)
	if err != nil {
		return nil, err
	}
	parts := splitNUL(out)
	if code != 0 || len(parts) != 3*len(cs) {
		return nil, shellProblem(code, errOut)
	}
	res := make([]checked, len(cs))
	for i := range cs {
		res[i] = checked{status: parts[3*i], path: parts[3*i+1], real: cleanPath(parts[3*i+2])}
	}
	return res, nil
}

type checkFiles struct {
	given  []string
	values []string
}

func commandCheck(values int) string {
	var own strings.Builder
	for i := range values {
		fmt.Fprintf(&own, "unset %[1]s%[3]d\n%[1]s%[3]d=$%[2]s%[3]d\nunset %[2]s%[3]d\n", entryValue, entryFile, i)
	}
	return own.String() + filesCheck + carried("look \"$%s\"\n", entryValue, values)
}

func (f checkFiles) args(c *command) []string {
	return append([]string{strconv.Itoa(len(f.given)), c.Dir, c.Program}, f.given...)
}

func (t *containerTarget) checkCommand(ctx context.Context, c *command, r run, files checkFiles) (checked, *entry, error) {
	if t.oneEntry(r) {
		res, e, err := t.enter(ctx, c, r, files)
		if err == nil || errors.Is(err, errNoAnswer) {
			return res, e, err
		}
	}
	args := append([]string{containerShell, "-c", commandCheck(len(files.values)), "proctor-check"}, files.args(c)...)
	out, errOut, code, err := t.api.script(ctx, t.id(), args, carry(entryFile, files.values))
	if err != nil {
		return checked{}, nil, err
	}
	res, err := files.read(out)
	if code != 0 || err != nil {
		return checked{}, nil, shellProblem(code, errOut)
	}
	return res, nil, nil
}

var errCheckAnswer = errors.New("the check's answer isn't whole")

func (f checkFiles) read(out []byte) (checked, error) {
	parts := splitNUL(out)
	if len(parts) < 3 {
		return checked{}, errCheckAnswer
	}
	res := checked{status: parts[0], path: parts[1], real: cleanPath(parts[2])}
	if res.status != "ok" {
		return res, nil
	}
	files := len(f.given) + len(f.values)
	if len(parts) != 4+2*files {
		return checked{}, errCheckAnswer
	}
	res.wd = strings.TrimSuffix(parts[3], "\n")
	if !strings.HasPrefix(res.wd, "/") {
		return checked{}, errCheckAnswer
	}
	for i := range files {
		kind := parts[4+2*i]
		res.files = append(res.files, checkedFile{there: kind != "none", folder: kind == "dir", real: cleanPath(parts[5+2*i])})
	}
	return res, nil
}

type failedCheck struct{ error }

func shellProblem(code int, errOut []byte) error {
	msg := strings.Join(strings.Fields(string(bytes.ToValidUTF8(errOut, []byte("?")))), " ")
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	if msg == "" {
		msg = "no message"
	}
	return failedCheck{fmt.Errorf("the driver's check in the container exited %d (%s); the driver needs %s in the container, a POSIX shell, to check a program and to start, signal and stop a command", code, msg, containerShell)}
}

func (r checked) problem(c *command, where string) error {
	switch r.status {
	case "ok":
		return nil
	case "nodir":
		return fmt.Errorf("dir %s isn't a folder in %s (%s)", c.Dir, where, policyRule)
	case "notfound":
		return fmt.Errorf("program %s isn't on the PATH of %s; install it in the container's image, or give program as its absolute path in the container (%s)", c.Program, where, policyRule)
	case "missing":
		return fmt.Errorf("program %s (%s) isn't in %s; give program the path of a file there (%s)", c.Program, r.path, where, policyRule)
	case "notfile":
		return fmt.Errorf("program %s (%s) isn't a regular file in %s; point program at the program file itself (%s)", c.Program, r.path, where, policyRule)
	case "notexec":
		return fmt.Errorf("program %s (%s) isn't executable in %s; the driver runs it directly, without a shell, so set its executable bit (chmod +x, with a #! line for a script) (%s)", c.Program, r.path, where, policyRule)
	}
	return fmt.Errorf("program %s: the driver's check in %s answered %q", c.Program, where, r.status)
}

func (d *driver) checkContainerProgram(c *command, res checked) error {
	if res.real == "" {
		what := "program " + c.Program
		if res.path != c.Program {
			what += " (" + res.path + ")"
		}
		return d.linksUnread(what, "")
	}
	return d.checkContainerObserved([]string{res.path, res.real}, "program "+c.Program, "")
}

func (d *driver) linksUnread(what, hint string) error {
	return fmt.Errorf("readlink -f in %s can't tell where %s leads, so it may lie in the repository's unprotected tree; to follow a link, an observe command needs a readlink there that is on the PATH, takes -f, may search the folders on the way, and has room for its arguments beside the container's and the step's variables%s (%s)", d.target.describe(), what, hint, locationRule)
}

func (t *containerTarget) repositoryMount(p string) (mount, string, bool) {
	t.mu.Lock()
	mounts := t.info.Mounts
	t.mu.Unlock()
	best := -1
	for i, m := range mounts {
		d := path.Clean(m.Destination)
		if p != d && !strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/") {
			continue
		}
		if best < 0 || len(d) > len(path.Clean(mounts[best].Destination)) {
			best = i
		}
	}
	if best < 0 || mounts[best].Type != "bind" || !filepath.IsAbs(mounts[best].Source) {
		return mount{}, "", false
	}
	m := mounts[best]
	rest := strings.TrimPrefix(p, path.Clean(m.Destination))
	return m, filepath.Join(m.Source, filepath.FromSlash(rest)), true
}

func (d *driver) checkContainerObserved(paths []string, what, hint string) error {
	return d.checkContainerObservedAs(paths, what, hint, "use a program outside the repository")
}

func (d *driver) checkContainerObservedAs(paths []string, what, hint, outside string) error {
	seen := map[string]bool{}
	for _, p := range paths {
		if !strings.HasPrefix(p, "/") || seen[p] {
			continue
		}
		seen[p] = true
		m, host, ok := d.target.repositoryMount(p)
		if !ok {
			continue
		}
		if _, inside := d.repo.inside(host); !inside {
			if real, err := filepath.EvalSymlinks(host); err != nil {
				continue
			} else if _, inside := d.repo.inside(real); !inside {
				continue
			}
		}
		at := fmt.Sprintf("%s (%s in %s, which mounts %s there from %s)", what, p, d.target.describe(), m.Destination, m.Source)
		if err := d.repo.checkObservedAs(host, at, hint, outside); err != nil {
			return err
		}
	}
	return nil
}

func (d *driver) checkContainerFolder(paths []string, what, hint string) error {
	if err := d.checkContainerObservedAs(paths, what, hint, "name a folder outside the repository"); err != nil {
		return err
	}
	p := paths[len(paths)-1]
	t := d.target
	holds := func(at string) error {
		return fmt.Errorf("%s is a folder that holds the repository, so the program can read the repository's unprotected tree, where a pull request could change what the check reports; name a folder under %s/ or a protected_paths folder, or one outside the repository%s (%s)", at, d.repo.protectedRoot, hint, locationRule)
	}
	if m, host, ok := t.repositoryMount(p); ok && d.repo.holdsRepository(host) {
		return holds(fmt.Sprintf("%s (%s in %s, which mounts %s there from %s)", what, p, t.describe(), m.Destination, m.Source))
	}
	t.mu.Lock()
	mounts := t.info.Mounts
	t.mu.Unlock()
	below := strings.TrimSuffix(path.Clean(p), "/") + "/"
	for _, m := range mounts {
		dest := path.Clean(m.Destination)
		if !strings.HasPrefix(dest, below) || m.Type != "bind" || !filepath.IsAbs(m.Source) {
			continue
		}
		at := fmt.Sprintf("%s (%s in %s, which holds %s, mounted from %s)", what, p, t.describe(), m.Destination, m.Source)
		if d.repo.holdsRepository(m.Source) {
			return holds(at)
		}
		_, inside := d.repo.inside(m.Source)
		if !inside {
			if real, err := filepath.EvalSymlinks(m.Source); err == nil {
				_, inside = d.repo.inside(real)
			}
		}
		if !inside {
			continue
		}
		if err := d.repo.checkObserved(m.Source, at, hint); err != nil {
			return err
		}
	}
	return nil
}

func (d *driver) containerViews(wd string) []folderView {
	var out []folderView
	p := path.Clean(wd)
	for {
		v := folderView{}
		if _, host, ok := d.target.repositoryMount(p); ok {
			rel, inside := d.repo.inside(host)
			if !inside {
				if real, err := filepath.EvalSymlinks(host); err == nil {
					rel, inside = d.repo.inside(real)
				}
			}
			v = folderView{rel: rel, inside: inside, protected: inside && d.repo.protected(rel), host: host}
		}
		out = append(out, v)
		parent := path.Dir(p)
		if parent == p {
			return out
		}
		p = parent
	}
}

func (d *driver) prepareContainer(ctx context.Context, c *command, a callArgs, r run) (run, error) {
	if err := d.target.current(ctx); err != nil {
		return run{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var files []argFile
	var asked checkFiles
	if c.Kind == protocol.KindObserve {
		files = argFiles(c, r.argv[1:], "the container's working folder")
		for _, f := range files {
			asked.given = append(asked.given, f.path)
		}
		for _, name := range slices.Sorted(maps.Keys(a.Env)) {
			if v := a.Env[name]; v != "" && len(v) < containerPathMax {
				files = append(files, argFile{path: v, what: fmt.Sprintf("the step's env %s (%s)", name, v)})
				asked.values = append(asked.values, v)
			}
		}
	}
	res, e, err := d.target.checkCommand(cctx, c, r, asked)
	if err != nil {
		return run{}, protocol.Errorf(dockerCause(err, protocol.CauseUnreachable), "command %s: %s: %v", c.Name, d.target.describe(), err)
	}
	if err := d.judgeContainer(c, r.argv, files, res); err != nil {
		e.leave()
		return run{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v", c.Name, err)
	}
	r.path, r.entry = res.path, e
	return r, nil
}

func (d *driver) judgeContainer(c *command, argv []string, files []argFile, res checked) error {
	if err := res.problem(c, d.target.describe()); err != nil {
		return err
	}
	if c.Kind != protocol.KindObserve {
		return nil
	}
	if err := d.checkContainerProgram(c, res); err != nil {
		return err
	}
	for i, f := range files {
		at := res.files[i]
		if !at.there {
			continue
		}
		if at.real == "" {
			return d.linksUnread(f.what, f.hint)
		}
		p := f.path
		if !strings.HasPrefix(p, "/") {
			p = at.real
		}
		check := d.checkContainerObserved([]string{p, at.real}, f.what, f.hint)
		if at.folder {
			check = d.checkContainerFolder([]string{p, at.real}, f.what, f.hint)
		}
		if check != nil {
			return check
		}
	}
	return d.repo.runnerProblem(c, argv[1:], true, d.containerViews(res.wd))
}

func (d *driver) readyContainer(ctx context.Context) protocol.ReadyResult {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	msg, lasting := d.target.settle(ctx)
	if msg != "" {
		return protocol.ReadyResult{Detail: msg, Lasting: lasting}
	}
	names := slices.Sorted(maps.Keys(d.commands))
	cs := make([]*command, len(names))
	for i, name := range names {
		cs[i] = d.commands[name]
	}
	res, err := d.target.checkPrograms(ctx, cs)
	if err != nil {
		_, failed := errors.AsType[failedCheck](err)
		return protocol.ReadyResult{Detail: fmt.Sprintf("%s: %v", d.target.describe(), err), Lasting: failed}
	}
	for i, c := range cs {
		if err := res[i].problem(c, d.target.describe()); err != nil {
			return protocol.ReadyResult{Detail: fmt.Sprintf("command %s: %v", c.Name, err), Lasting: c.Kind == protocol.KindObserve}
		}
		if c.Kind == protocol.KindObserve {
			if err := d.checkContainerProgram(c, res[i]); err != nil {
				return protocol.ReadyResult{Detail: fmt.Sprintf("command %s: %v", c.Name, err), Lasting: true}
			}
		}
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("%s in %s, where %s", plural.Word(len(cs), "1 command resolves to a program", fmt.Sprintf("%d commands resolve to programs", len(cs))), d.target.describe(), plural.Word(len(cs), "it runs", "they run"))}
}

func (t *containerTarget) isolation() (bool, string) {
	t.mu.Lock()
	info, volumes := t.info, t.volumes
	t.mu.Unlock()
	h := info.HostConfig
	var gaps []string
	if h.Privileged {
		gaps = append(gaps, "it is privileged")
	}
	for _, ns := range []struct{ name, mode string }{{"PID", h.PidMode}, {"IPC", h.IpcMode}, {"network", h.NetworkMode}, {"UTS", h.UTSMode}} {
		other, joins := strings.CutPrefix(ns.mode, "container:")
		switch {
		case ns.mode == "host":
			gaps = append(gaps, "it shares the host's "+ns.name+" namespace")
		case joins:
			gaps = append(gaps, "it shares the "+ns.name+" namespace of container "+shortID(other))
		}
	}
	if len(h.CapAdd) > 0 {
		gaps = append(gaps, "it adds capabilities "+strings.Join(h.CapAdd, ", "))
	}
	if len(h.Devices) > 0 {
		var devs []string
		for _, dv := range h.Devices {
			devs = append(devs, dv.PathOnHost)
		}
		gaps = append(gaps, "it is given the host's devices "+strings.Join(devs, ", "))
	}
	if len(h.DeviceCgroupRules) > 0 {
		gaps = append(gaps, "it may open the host's devices that match "+strings.Join(h.DeviceCgroupRules, ", "))
	}
	if len(h.DeviceRequests) > 0 {
		gaps = append(gaps, "it is given devices of the host, such as GPUs, through a device request")
	}
	if h.MaskedPaths != nil && len(*h.MaskedPaths) == 0 {
		gaps = append(gaps, "it masks none of the kernel's paths, as with --security-opt systempaths=unconfined")
	}
	if h.ReadonlyPaths != nil && len(*h.ReadonlyPaths) == 0 {
		gaps = append(gaps, "it keeps none of the kernel's paths read-only, as with --security-opt systempaths=unconfined")
	}
	for _, o := range h.SecurityOpt {
		switch strings.ReplaceAll(o, ":", "=") {
		case "seccomp=unconfined", "apparmor=unconfined", "label=disable":
			gaps = append(gaps, "it runs with security option "+o)
		}
	}
	var mounts []string
	for _, m := range info.Mounts {
		if gap := mountGap(info, m, volumes[m.Name]); gap != "" {
			gaps = append(gaps, gap)
		}
		mode := "read-only"
		if m.RW {
			mode = "writable"
		}
		mounts = append(mounts, fmt.Sprintf("%s %s %s", m.Destination, m.Type, mode))
	}
	slices.Sort(mounts)
	user := info.Config.User
	if user == "" {
		user = "the image's default user"
	}
	shown := "none"
	if len(mounts) > 0 {
		shown = strings.Join(mounts, ", ")
	}
	facts := fmt.Sprintf("container %s (%s, image %s) runs each command as %s, with network %s, read-only root %t, capabilities dropped %s, and mounts %s", strings.TrimPrefix(info.Name, "/"), shortID(info.ID), info.Config.Image, user, orDefault(h.NetworkMode), h.ReadonlyRootfs, listOrNone(h.CapDrop), shown)
	if len(gaps) > 0 {
		return false, facts + "; it doesn't keep a command off the host, since " + strings.Join(gaps, "; ")
	}
	return true, facts
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

func mountGap(info inspected, m mount, v volume) string {
	reaches := dockersocket.Mount(m.Type, m.Source, m.Destination) || dockersocket.Source(m.Type, m.Destination)
	switch m.Type {
	case "tmpfs":
		return ""
	case "volume":
		if v.Driver != "local" {
			return fmt.Sprintf("it mounts volume %s at %s, whose driver %s isn't local, so nothing tells whether it reaches Docker's socket", m.Name, m.Destination, v.Driver)
		}
		subpath := ""
		for _, asked := range info.HostConfig.Mounts {
			if asked.Target == m.Destination && asked.VolumeOptions != nil {
				subpath = asked.VolumeOptions.Subpath
			}
		}
		reaches = dockersocket.Volume{Type: v.Options["type"], Options: v.Options["o"], Device: v.Options["device"]}.Reaches(m.Destination, subpath)
	}
	if !reaches {
		return ""
	}
	return fmt.Sprintf("it mounts %s at %s, which reaches Docker's socket or the folder that holds it", m.Source, m.Destination)
}

func (d *driver) containerProofs(observe int) []protocol.Proof {
	t := d.target
	where := t.describe()
	proofs := []protocol.Proof{{
		Name:   "observe_files",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("each of the %d observe commands runs a program file in %s, and is given argument files and folders, and files and folders a step's env values name there, none of which is in, or is a folder that holds, a folder the container mounts from the repository's unprotected tree, followed through links in the container and on this machine; a runner, such as make, npm, go or python -m, finds the project files it reads from its working folder, such as a Makefile, package.json or go.mod, in no such folder; the driver checks it again in the container before every run (%s). The container's own files are the environment's, as the application's are: it doesn't prove what the container's image holds, which may come from the tested commit, nor what the program reads or runs beyond those files, nor that no other process of the same user in the container changes a command's result", observe, where, locationRule),
	}}
	ok, facts := t.isolation()
	isolated := protocol.Proof{Name: "sandbox", Status: protocol.ProofUnproven, Detail: "every command runs in " + where + " through Docker's API at " + t.socket + ", never on this machine, with only the container's own variables and the ones its command's env, fixed_env and step_env give; " + facts}
	if ok {
		isolated.Status = protocol.ProofProven
		isolated.Detail += "; Docker reported it unprivileged, in its own PID, IPC, network and UTS namespaces, with no added capability or device, no unconfined security option and no mount the driver recognizes, by its path or its volume's options, as Docker's socket or a folder that holds it, as the driver read it when it became ready. Every command runs in that container, by its ID. It proves what Docker reports, not Docker's own isolation: the container shares the host's kernel, and what its image and mounts hold, and what its network reaches, are the environment's"
	}
	proofs = append(proofs, isolated)
	if started := startCommands(d.commands); len(started) > 0 {
		proofs = append(proofs, protocol.Proof{
			Name:   "processes",
			Status: protocol.ProofProven,
			Detail: fmt.Sprintf("each process a step starts with cli.start (commands %s) runs in %s in a process group of its own, which docker exec gives it; the driver signals the group in the container with its %s, and when the handle closes at the end of the scenario sends it SIGTERM, then SIGCONT, waits up to the command's grace for the program, then kills the group with SIGKILL; a keeper process on this machine, in a session of its own, kills every group the driver started that is still running as soon as the driver ends, however it ends. It doesn't prove that nothing left the group: a process that makes a group or session of its own isn't stopped (%s)", strings.Join(started, ", "), where, containerShell, processRule),
		})
	}
	return proofs
}

type argFile struct {
	path string
	what string
	hint string
}

func argFiles(c *command, args []string, from string) []argFile {
	if c.Dir != "" {
		from = c.Dir + "/"
	}
	var out []argFile
	ru, _ := findRunner(c, args, true)
	for i, a := range args {
		if a == "" || strings.ContainsRune(a, 0) || c.FileArgs != nil && !slices.Contains(*c.FileArgs, i+1) {
			continue
		}
		paths := []string{a}
		if strings.HasPrefix(a, "-") {
			paths = nil
			if ru != nil && !slices.Contains(ru.flags, a) {
				paths = attachedPaths(a)
			}
			if _, value, _ := strings.Cut(a, "="); value != "" && !slices.Contains(paths, value) {
				paths = append(paths, value)
			}
		}
		hint := ""
		if c.FileArgs == nil {
			hint = fmt.Sprintf(", or, if the program doesn't read argument %d as a path from %s, list in the command's file_args the positions of the arguments that do (file_args: [] when none does)", i+1, from)
		}
		for _, p := range paths {
			out = append(out, argFile{path: p, what: fmt.Sprintf("argument %d (%s)", i+1, a), hint: hint})
		}
	}
	return out
}

func (t *containerTarget) kill(ctx context.Context, script, name string, pids ...int) error {
	cmd := []string{containerShell, "-c", script, "proctor-kill", name}
	for _, pid := range pids {
		cmd = append(cmd, strconv.Itoa(pid))
	}
	_, errOut, code, err := t.api.script(ctx, t.id(), cmd, nil)
	if err != nil {
		return err
	}
	if code != 0 {
		return shellProblem(code, errOut)
	}
	return nil
}
