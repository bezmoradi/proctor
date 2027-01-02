package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	entryPrefix = "proctor_entry_"
	entryFile   = entryPrefix + "file_"
	entryEnv    = entryPrefix + "env_"
	entryValue  = entryPrefix + "value_"

	entryCheck = `proctor_entry_mark=$1 proctor_entry_launch=$2; shift 2
(
`
	entryChecked = `) </dev/null || exit
`
	entryAnswer = `printf '%s0\n' "$proctor_entry_mark"
printf '%s0\n' "$proctor_entry_mark" >&2
`
	entryWait = `shift "$(($1 + 3))"
IFS= TMOUT=0 read -r proctor_entry_path || exit 0
`
	entryLaunch = `set -- "$proctor_entry_launch" proctor-launch "$proctor_entry_mark" "$proctor_entry_path" "$@"
unset proctor_entry_launch proctor_entry_mark proctor_entry_path
exec ` + containerShell + ` -c "$@"`
	entryNoInput = ` </dev/null`
)

var (
	containerOwnEnv = regexp.MustCompile(`^(SHLVL=|` + entryPrefix + `)`)
	shellOwnEnv     = regexp.MustCompile(`^(_|BASH.*|COMP_.*|DIRSTACK|EPOCH.*|EUID|FUNCNAME|GROUPS|HISTCMD|LINENO|OLDPWD|OPT(ARG|ERR|IND)|PIPESTATUS|PPID|PWD|S?RANDOM|SECONDS|SHELLOPTS|SHLVL|UID|` + entryPrefix + `.*)=|^HOME=$`)
)

type entry struct {
	a        *attached
	execID   string
	mark     string
	launched bool
}

func (e *entry) launch(program string) error {
	if _, err := io.WriteString(e.a.conn, program+"\n"); err != nil {
		return err
	}
	e.launched = true
	return nil
}

func (e *entry) leave() {
	if e != nil && !e.launched {
		_ = e.a.conn.Close()
	}
}

func carry(prefix string, values []string) []string {
	env := make([]string, len(values))
	for i, v := range values {
		env[i] = fmt.Sprintf("%s%d=%s", prefix, i, v)
	}
	return env
}

func carried(format, prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, format, prefix+strconv.Itoa(i))
	}
	return b.String()
}

func entryScript(files, env int, noInput bool) string {
	hide, try, set := "", "", ""
	if env > 0 {
		export := "export" + carried(` "$%s"`, entryEnv, env)
		hide = "unset" + carried(" %s", entryEnv, env) + "\n"
		try, set = "("+export+") 2>/dev/null || exit\n", export+" 2>/dev/null\n"
	}
	forget := "unset SHLVL" + carried(" %s", entryFile, files) + carried(" %s", entryEnv, env) + "\n"
	launch := entryLaunch
	if noInput {
		launch += entryNoInput
	}
	return entryCheck + hide + commandCheck(files) + entryChecked + try + entryAnswer + entryWait + set + forget + launch + "\n"
}

func (t *containerTarget) oneEntry(r run) bool {
	t.mu.Lock()
	own := t.info.Config.Env
	t.mu.Unlock()
	return r.tty == nil && !slices.ContainsFunc(own, containerOwnEnv.MatchString) && !slices.ContainsFunc(r.env, shellOwnEnv.MatchString)
}

func (t *containerTarget) enter(ctx context.Context, c *command, r run, files checkFiles) (checked, *entry, error) {
	mark, err := newEndMark()
	if err != nil {
		return checked{}, nil, err
	}
	cmd := []string{containerShell, "-c", entryScript(len(files.values), len(r.env), r.givesNoInput()), "proctor-check", mark, launchScript + r.then}
	cmd = append(append(cmd, files.args(c)...), r.argv[1:]...)
	id, err := t.api.create(ctx, t.id(), cmd, run{env: append(carry(entryFile, files.values), carry(entryEnv, r.env)...), dir: r.dir})
	if err != nil {
		return checked{}, nil, err
	}
	a, err := t.api.attach(ctx, id, false, apiTimeout)
	if err != nil {
		return checked{}, nil, err
	}
	e := &entry{a: a, execID: id, mark: mark}
	stop := context.AfterFunc(ctx, func() { _ = a.conn.Close() })
	out, err := a.answer(mark)
	if !stop() {
		return checked{}, nil, errNoAnswer
	}
	var res checked
	if err == nil {
		res, err = files.read(out)
	}
	if err == nil && strings.Contains(res.path, "\n") {
		err = errors.New("the program's path holds a line break, which the go-ahead can't carry")
	}
	if err != nil {
		e.leave()
		return checked{}, nil, err
	}
	return res, e, nil
}

func (t *containerTarget) secondEntry(ctx context.Context, r run) (*entry, error) {
	e := &entry{}
	cmd := []string{containerShell, "-c", terminalLaunchScript, "proctor-launch"}
	if r.tty == nil {
		mark, err := newEndMark()
		if err != nil {
			return nil, err
		}
		e.mark, cmd = mark, []string{containerShell, "-c", launchScript + r.then, "proctor-launch", mark}
	}
	id, err := t.api.create(ctx, t.id(), append(append(cmd, r.path), r.argv[1:]...), r)
	e.execID = id
	return e, err
}

func (a *attached) answer(mark string) ([]byte, error) {
	var out limited
	codes := make(chan int, 2)
	stdout := &markedOutput{out: &out, mark: []byte(mark), code: codes}
	stderr := &markedOutput{out: io.Discard, mark: []byte(mark), code: codes}
	for len(codes) < cap(codes) {
		if err := a.frame(stdout, stderr); err != nil {
			return nil, err
		}
	}
	return out.buf.Bytes(), nil
}
