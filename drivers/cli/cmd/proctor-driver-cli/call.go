package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/jsonl"
	"github.com/bezmoradi/proctor/protocol/onejson"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	streamStdout        = "stdout"
	streamStderr        = "stderr"
	outputClosable      = runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	defaultDeadline     = 10 * time.Second
	excerptBytes        = 1 << 10
	requestExcerptBytes = 4 << 10
	answerBudget        = 14 << 20
)

type callArgs struct {
	Command    string            `json:"command"`
	Args       []string          `json:"args"`
	Stdin      *string           `json:"stdin"`
	Env        map[string]string `json:"env"`
	CloseStdin bool              `json:"close_stdin"`
	CloseOut   bool              `json:"close_stdout"`
	CloseErr   bool              `json:"close_stderr"`
	Cols       *int              `json:"cols"`
	Rows       *int              `json:"rows"`
	Background *string           `json:"background"`
	Answers    any               `json:"answers"`
}

var operations = []string{opRun, opStart, opOutput, opSignal, opStdin, opScreen, opResize, opRPC, opMessages}

type prepared struct {
	c       *command
	a       callArgs
	r       run
	started string
}

func (d *driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.repo == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the cli driver has no connection")
	}
	if p.Credential != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no credential", p.Op)
	}
	switch p.Op {
	case opRun:
		return d.callRun(ctx, p)
	case opStart:
		return d.callStart(ctx, p)
	case opOutput, opSignal, opStdin, opScreen, opResize, opRPC, opMessages:
		return d.callProcess(ctx, p)
	}
	return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "unknown operation %q; the cli driver has %s", p.Op, strings.Join(operations, ", "))
}

func (d *driver) prepare(ctx context.Context, p protocol.CallParams) (prepared, error) {
	if p.Handle != "" {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no handle", p.Op)
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v", p.Op, err)
	}
	c := d.commands[a.Command]
	switch {
	case c == nil:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %q isn't declared in the cli driver's policy (%s)", a.Command, argsRule)
	case len(a.Args) > c.ExtraArgs:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s takes at most %s from a step, not %d (%s)", c.Name, plural.Count(c.ExtraArgs, "argument"), len(a.Args), argsRule)
	case a.Stdin != nil && len(*a.Stdin) > stdinLimit:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "stdin holds %d bytes; at most %d are allowed (%s)", len(*a.Stdin), stdinLimit, argsRule)
	case a.CloseStdin && p.Op != opStart:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "close_stdin is for cli.start; cli.run always closes stdin once it is written (%s)", argsRule)
	}
	if why := checkClose(c, a, d.target != nil); why != "" {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", why, processRule)
	}
	tty, err := terminalSpec(c, a, p.Op)
	if err != nil {
		return prepared{}, err
	}
	answers, err := rpcSpec(c, a, p.Op)
	if err != nil {
		return prepared{}, err
	}
	for _, s := range a.Args {
		if strings.ContainsRune(s, 0) {
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "an argument holds a NUL character (%s)", argsRule)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.Env)) {
		switch {
		case !slices.Contains(c.StepEnv, name):
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s doesn't let a step set %s: its step_env lists %s (%s)", c.Name, name, listOrNone(c.StepEnv), argsRule)
		case strings.ContainsRune(a.Env[name], 0):
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "the step's env %s holds a NUL character (%s)", name, argsRule)
		}
	}
	argv := append(append([]string{c.Program}, c.Args...), a.Args...)
	stdin := ""
	if a.Stdin != nil {
		stdin = *a.Stdin
	}
	if d.target != nil {
		then := exitWithProgram
		if p.Op == opStart {
			then = keepOutputOpen
		}
		r, err := d.prepareContainer(ctx, c, a, run{argv: argv, dir: c.Dir, env: d.environ(c, a.Env, false), stdin: stdin, grace: c.grace, closeStdin: a.CloseStdin || p.Op != opStart, tty: tty, answers: answers, then: then})
		if err != nil {
			return prepared{}, err
		}
		return prepared{c: c, a: a, r: r, started: r.path + " in " + d.target.describe()}, nil
	}
	prog, err := d.repo.resolve(c)
	if err != nil {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v", c.Name, err)
	}
	dir, err := d.repo.workDir(c.Dir)
	if err != nil {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: dir: %v", c.Name, err)
	}
	if c.Kind == protocol.KindObserve {
		if err := d.repo.checkArgFiles(c, argv[1:], true); err != nil {
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v", c.Name, err)
		}
		if err := d.repo.checkEnvFiles(c, a.Env); err != nil {
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v", c.Name, err)
		}
	}
	path, started := prog, c.Program
	if w := d.wrapper; w != nil {
		if err := w.unchanged(); err != nil {
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s: %v", c.Name, err)
		}
		argv = append(append(append([]string{w.path}, w.args...), prog), argv[1:]...)
		path, started = w.path, "the wrapper "+w.path
	}
	r := run{path: path, argv: argv, dir: dir, env: d.environ(c, a.Env, true), stdin: stdin, grace: c.grace, offline: c.Network == networkNone, closeStdin: a.CloseStdin, closeOut: a.closedOutput(), tty: tty, wrapped: d.wrapper != nil, answers: answers}
	return prepared{c: c, a: a, r: r, started: started}, nil
}

func (d *driver) callRun(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	began := time.Now()
	pr, err := d.prepare(ctx, p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	defer pr.r.entry.leave()
	c := pr.c
	limit, deadline := defaultDeadline, defaultDeadline
	if p.DeadlineMS > 0 {
		deadline = time.Duration(p.DeadlineMS) * time.Millisecond
	}
	if dl, ok := ctx.Deadline(); ok {
		limit = time.Until(dl)
	}
	if c.limit > 0 && c.limit < limit {
		limit = c.limit
	}
	whole := deadline
	if c.limit > 0 {
		whole = min(whole, c.limit)
	}
	pr.r.limit, pr.r.grace = limit, min(pr.r.grace, whole/2)
	var out outcome
	if d.target != nil {
		out, err = d.runInContainer(ctx, pr.r, c, began)
	} else {
		out, err = execute(ctx, pr.r, &d.keeper)
	}
	if _, ok := errors.AsType[*protocol.Error](err); ok {
		return protocol.CallResult{}, err
	}
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(dockerCause(err, protocol.CauseInvalidRequest), "command %s: cannot start %s: %v", c.Name, pr.started, err)
	}
	fact := out.fact(c.Name)
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         summary(c, out, deadline),
		RequestExcerpt:  d.requestExcerpt(pr),
		ResponseExcerpt: responseExcerpt(out),
		DurationMS:      out.duration.Milliseconds(),
	}}, nil
}

func (d *driver) callStart(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	began := time.Now()
	pr, err := d.prepare(ctx, p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	defer pr.r.entry.leave()
	c := pr.c
	switch {
	case !c.Start:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "command %s isn't declared with start: true, so a step can only run it with cli.run (%s)", c.Name, processRule)
	case d.procs.count() >= maxProcesses:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the scenario already has %d processes open, the most it may have; each stops when the scenario ends; start fewer processes in one scenario (%s)", maxProcesses, processRule)
	}
	pr.r.limit = c.limit
	if c.limit > 0 {
		pr.r.grace = min(pr.r.grace, c.limit/2)
	}
	var proc *process
	if d.target != nil {
		proc, err = d.startContainer(ctx, pr.r, c)
	} else {
		proc, err = startProcess(pr.r, c, &d.keeper)
	}
	if _, ok := errors.AsType[*protocol.Error](err); ok {
		return protocol.CallResult{}, err
	}
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(dockerCause(err, protocol.CauseInvalidRequest), "command %s: cannot start %s: %v", c.Name, pr.started, err)
	}
	d.procs.add(proc)
	pid := proc.pid
	lifetime := "until the scenario ends"
	if c.limit > 0 {
		lifetime = fmt.Sprintf("until the scenario ends or its timeout of %s", duration.Format(c.limit))
	}
	return protocol.CallResult{
		Fact:   map[string]any{"command": c.Name, "pid": pid, "started": true},
		Handle: proc.id,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("act command %s started as pid %d in process group %d%s, which runs %s", c.Name, pid, proc.group, proc.where, lifetime),
			RequestExcerpt: d.requestExcerpt(pr),
			DurationMS:     time.Since(began).Milliseconds(),
		},
	}, nil
}

type stdinArgs struct {
	Text  *string  `json:"text"`
	Close bool     `json:"close"`
	Keys  []string `json:"keys"`
	Paste *string  `json:"paste"`
}

type resizeArgs struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

func (d *driver) callProcess(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	began := time.Now()
	if p.Handle == "" {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s works on a process a cli.start opened; name it with on (%s)", p.Op, processRule)
	}
	proc, err := d.procs.get(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	done := func(fact map[string]any, summary string) (protocol.CallResult, error) {
		return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: summary, DurationMS: time.Since(began).Milliseconds()}}, nil
	}
	switch p.Op {
	case opRPC:
		return d.callRPC(ctx, proc, p.Args, began)
	case opMessages:
		return proc.callMessages(p.Args, began)
	case opOutput:
		if p.Args != nil {
			if m, isObject := p.Args.(map[string]any); !isObject || len(m) > 0 {
				return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no with (%s)", p.Op, processRule)
			}
		}
		if proc.rpc != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s speaks JSON-RPC on its stdout; read what it sent with cli.messages, which also gives its exit code and stderr (%s)", p.Op, proc.c.Name, processRule)
		}
		fact, summary := proc.fact()
		stdout, _, _ := proc.stdout.snapshot()
		stderr, _, _ := proc.stderr.snapshot()
		res, _ := done(fact, summary)
		res.Evidence.ResponseExcerpt = responseExcerpt(outcome{stdout: stdout, stderr: stderr})
		return res, nil
	case opScreen:
		if p.Args != nil {
			if m, isObject := p.Args.(map[string]any); !isObject || len(m) > 0 {
				return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no with (%s)", p.Op, processRule)
			}
		}
		if proc.tty == nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s doesn't run on a terminal, so it has no screen; give it terminal: true in the cli driver's policy, or read what it wrote with cli.output (%s)", p.Op, proc.c.Name, processRule)
		}
		fact, summary := proc.screenFact()
		res, _ := done(fact, summary)
		res.Evidence.ResponseExcerpt = screenExcerpt(fact)
		return res, nil
	case opResize:
		var a resizeArgs
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v (%s)", p.Op, err, processRule)
		}
		if err := checkSize(a.Cols, a.Rows); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v (%s)", p.Op, err, processRule)
		}
		if proc.tty == nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s doesn't run on a terminal, so it has no window to resize; give it terminal: true in the cli driver's policy (%s)", p.Op, proc.c.Name, processRule)
		}
		if err := proc.tty.setSize(a.Cols, a.Rows); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "command %s: resizing its terminal to %d × %d failed: %v", proc.c.Name, a.Cols, a.Rows, err)
		}
		return done(map[string]any{"command": proc.c.Name, "cols": a.Cols, "rows": a.Rows}, fmt.Sprintf("resized the terminal of command %s (pid %d%s) to %d columns × %d rows, which sends it SIGWINCH", proc.c.Name, proc.pid, proc.where, a.Cols, a.Rows))
	case opSignal:
		return d.signal(ctx, proc, p, began)
	}
	var a stdinArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v (%s)", p.Op, err, processRule)
	}
	if proc.tty != nil {
		return d.typeKeys(ctx, proc, a, began)
	}
	if a.Keys != nil || a.Paste != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s doesn't run on a terminal, so keys and paste mean nothing to it; write its stdin with text, or give it terminal: true in the cli driver's policy (%s)", p.Op, proc.c.Name, processRule)
	}
	if proc.rpc != nil && a.Text != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: command %s speaks JSON-RPC on its stdin, so a step sends it messages with cli.rpc; cli.stdin can only close its stdin, with close: true (%s)", p.Op, proc.c.Name, processRule)
	}
	text := ""
	if a.Text != nil {
		text = *a.Text
	}
	switch {
	case a.Text == nil && !a.Close:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s needs text to write, close: true, or both (%s)", p.Op, processRule)
	case len(text) > stdinLimit:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "text holds %d bytes; at most %d are allowed (%s)", len(text), stdinLimit, processRule)
	case strings.ContainsRune(text, 0):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "text holds a NUL character (%s)", processRule)
	}
	n, err := proc.write(ctx, text, a.Close)
	if err != nil {
		return protocol.CallResult{}, err
	}
	summary := fmt.Sprintf("wrote %s to the stdin of command %s (pid %d)", plural.Count(n, "byte"), proc.c.Name, proc.pid)
	if a.Close {
		summary += ", then closed it"
	}
	res, _ := done(map[string]any{"command": proc.c.Name, "bytes": n, "closed": a.Close}, summary)
	res.Evidence.RequestExcerpt = plural.Count(len(text), "byte") + " on stdin"
	if a.Close {
		res.Evidence.RequestExcerpt += ", then close it"
	}
	return res, nil
}

func (d *driver) environ(c *command, step map[string]string, host bool) []string {
	var env []string
	for _, k := range passedEnv {
		if _, fixed := c.FixedEnv[k]; fixed || !host {
			continue
		}
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	for _, k := range c.Env {
		env = append(env, k+"="+d.env[k])
	}
	for _, k := range slices.Sorted(maps.Keys(c.FixedEnv)) {
		env = append(env, k+"="+c.FixedEnv[k])
	}
	for _, k := range slices.Sorted(maps.Keys(step)) {
		env = append(env, k+"="+step[k])
	}
	_, fixed := c.FixedEnv["TERM"]
	_, stepSet := step["TERM"]
	if c.Terminal && !fixed && !stepSet && !slices.Contains(c.Env, "TERM") {
		env = append(env, "TERM="+terminalTERM)
	}
	return env
}

func listOrNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func (o outcome) fact(name string) map[string]any {
	fact := map[string]any{
		"command":     name,
		"exit_code":   o.exitCode,
		"duration_ms": o.duration.Milliseconds(),
		"timed_out":   o.timedOut,
		"killed":      o.killed,
	}
	if o.signal != "" {
		fact["signal"] = o.signal
	}
	addStreams(fact, o.stdout, o.stdoutTotal, true, o.stderr, o.stderrTotal, true, true, o.late)
	o.usage.add(fact)
	return fact
}

func addStreams(fact map[string]any, out []byte, outTotal int64, outDone bool, errOut []byte, errTotal int64, errDone bool, whole bool, late bool) {
	stdout, stdoutCut := keep(out, outTotal, outDone)
	stderr, stderrCut := keep(errOut, errTotal, errDone)
	stdoutOver := stdoutCut
	stdoutCut, stderrCut = stdoutCut || late, stderrCut || late
	var stdoutJSON any
	hasJSON := false
	if whole && !stdoutCut {
		v, err := onejson.Decode(out)
		stdoutJSON, hasJSON = v, err == nil
	}
	room := answerBudget - jsonSize(stdout)
	if hasJSON {
		room -= jsonSize(stdoutJSON)
	}
	var lines jsonl.Lines
	hasLines, linesLeftOut := false, false
	if !stdoutCut {
		parsed, err := jsonl.Parse(out, jsonLine)
		switch size := jsonSize(parsed.Records) + jsonSize(parsed.Tail); {
		case err != nil:
		case size > room-jsonSize(stderr):
			linesLeftOut = true
		default:
			lines, hasLines = parsed, true
			room -= size
		}
	}
	stderrFitted := jsonSize(stderr) > room
	if stderrFitted {
		stderr, stderrCut = fitJSON(stderr, room), true
	}
	fact["stdout_text"] = stdout
	fact["stdout_truncated"] = stdoutCut
	fact["stderr_text"] = stderr
	fact["stderr_truncated"] = stderrCut
	fact["overflow"] = stdoutCut || stderrCut || linesLeftOut
	var why []string
	if late {
		why = append(why, "the command's output was still open after it ended, and Docker had not delivered the rest of it, so its last part may be missing")
	}
	if stdoutOver {
		why = append(why, fmt.Sprintf("stdout wrote %d bytes, past the %d kept", outTotal, streamLimit))
	}
	if linesLeftOut {
		why = append(why, fmt.Sprintf("stdout is JSON Lines, but its records with stdout_text and stderr_text would make the answer larger than the %d bytes the driver sends, so the fact has no stdout_jsonl", answerBudget))
	}
	switch {
	case stderrFitted:
		why = append(why, fmt.Sprintf("stderr wrote %d bytes, of which only the first %d are kept, since JSON escaping would make the answer larger than the driver protocol's %d-byte message", errTotal, len(stderr), protocol.MaxMessage))
	case stderrCut:
		why = append(why, fmt.Sprintf("stderr wrote %d bytes, past the %d kept", errTotal, streamLimit))
	}
	if len(why) > 0 {
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	if hasJSON {
		fact["stdout_json"] = stdoutJSON
	}
	if hasLines {
		fact["stdout_jsonl"] = lines.Records
		if lines.HasTail {
			fact["stdout_jsonl_tail"] = lines.Tail
		}
	}
}

func jsonLine(b []byte) (any, error) {
	v, err := onejson.Decode(b)
	if err != nil {
		return nil, errNotOneValue
	}
	return v, nil
}

var errNotOneValue = errors.New("the line isn't one JSON value")

func jsonSize(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return answerBudget + 1
	}
	return len(b)
}

func fitJSON(s string, room int) string {
	used := len(`""`)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if used += escapedSize(r, size); used > room {
			return s[:i]
		}
		i += size
	}
	return s
}

func escapedSize(r rune, size int) int {
	switch {
	case r == utf8.RuneError && size == 1:
		return 6
	case r == '\n', r == '\r', r == '\t', r == '"', r == '\\':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == '\u2028', r == '\u2029':
		return 6
	}
	return size
}

func keep(b []byte, total int64, done bool) (string, bool) {
	cut := total > int64(len(b))
	if cut || !done {
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0; i++ {
			if r, size := utf8.DecodeLastRune(b); r != utf8.RuneError || size != 1 {
				break
			}
			b = b[:len(b)-1]
		}
	}
	return string(b), cut
}

func summary(c *command, o outcome, deadline time.Duration) string {
	s := fmt.Sprintf("%s command %s exited %d in %d ms", c.Kind, c.Name, o.exitCode, o.duration.Milliseconds())
	if o.signal != "" {
		s = fmt.Sprintf("%s command %s was ended by SIG%s in %d ms", c.Kind, c.Name, o.signal, o.duration.Milliseconds())
	}
	if o.timedOut {
		limit, advice := fmt.Sprintf("the step's deadline of %s", duration.Format(deadline)), "set a longer timeout on the step, or give the command a timeout in the cli driver's policy in proctor.yaml, which steps without a timeout of their own then wait for"
		switch {
		case c.limit > 0 && c.limit <= deadline && c.inherits(clipolicy.Timeout):
			limit, advice = fmt.Sprintf("the command's timeout of %s (%s)", duration.Format(c.limit), c.place(clipolicy.Timeout)), "raise defaults.timeout in the cli driver's policy in proctor.yaml, or give the command a timeout of its own"
		case c.limit > 0 && c.limit <= deadline:
			limit, advice = fmt.Sprintf("the command's timeout of %s", duration.Format(c.limit)), "raise its timeout in the cli driver's policy in proctor.yaml"
		case c.limit > 0:
			advice = fmt.Sprintf("set a longer timeout on the step, up to the command's timeout of %s (%s), or remove it to wait that long", duration.Format(c.limit), c.place(clipolicy.Timeout))
		}
		s = fmt.Sprintf("%s command %s %s, after %d ms; to give it longer, %s", c.Kind, c.Name, stopText(o, limit), o.duration.Milliseconds(), advice)
	}
	if o.stdoutTotal > streamLimit || o.stderrTotal > streamLimit {
		s += "; output past 1 MiB was cut"
	}
	if o.late {
		s += "; its output was still open after it ended, so its last part may be missing"
	}
	if o.left {
		s += fmt.Sprintf("; a process it started had left its process group and still held its stdout or stderr %d ms later, so what that process wrote after the command ended isn't in the fact, and the driver can't stop it", drainGrace.Milliseconds())
	}
	if o.before >= slowDocker || o.after >= slowDocker {
		s += fmt.Sprintf("; Docker's API took %d ms before it started, checking the program in the container and creating the exec, and %d ms after it exited, killing its process group", o.before.Milliseconds(), o.after.Milliseconds())
	}
	return s
}

func stopText(o outcome, limit string) string {
	switch {
	case !o.termed:
		return "was killed with its process group at " + limit
	case o.killed:
		return fmt.Sprintf("got SIGTERM with its process group %s before %s, its grace, and was killed with it at that limit, still running", duration.Format(o.grace.Round(time.Millisecond)), limit)
	}
	end := fmt.Sprintf("exit code %d", o.exitCode)
	if o.signal != "" {
		end = "ended by SIG" + o.signal
	}
	return fmt.Sprintf("got SIGTERM with its process group %s before %s, its grace, and ended within it, %s", duration.Format(o.grace.Round(time.Millisecond)), limit, end)
}

func (d *driver) requestExcerpt(pr prepared) string {
	dir := pr.r.dir
	if d.target != nil {
		if dir == "" {
			dir = "its working folder"
		}
		dir = d.target.describe() + " at " + dir
	}
	s := requestExcerpt(pr.r.argv, dir, pr.a.Env, pr.a.Stdin, pr.r.offline)
	switch {
	case pr.a.CloseStdin && pr.a.Stdin == nil:
		s += " with stdin closed"
	case pr.a.CloseStdin:
		s += ", then close it"
	}
	if len(pr.r.closeOut) > 0 {
		s += " with " + strings.Join(pr.r.closeOut, " and ") + " closed"
	}
	return s
}

func requestExcerpt(argv []string, dir string, env map[string]string, stdin *string, offline bool) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = strconv.Quote(a)
	}
	args := strings.Join(quoted, " ")
	if len(args) > requestExcerptBytes {
		n := requestExcerptBytes
		for n > 0 && !utf8.RuneStart(args[n]) {
			n--
		}
		args = fmt.Sprintf("%s… [%d more bytes]", args[:n], len(args)-n)
	}
	s := fmt.Sprintf("exec [%s] in %s", args, dir)
	if len(env) > 0 {
		set := make([]string, 0, len(env))
		for _, k := range slices.Sorted(maps.Keys(env)) {
			set = append(set, k+"="+strconv.Quote(env[k]))
		}
		s += " with " + strings.Join(set, " ")
	}
	if offline {
		s += " without network"
	}
	if stdin != nil {
		s += " with " + plural.Count(len(*stdin), "byte") + " on stdin"
	}
	return s
}

func responseExcerpt(o outcome) string {
	head := func(b []byte) string {
		if len(b) > excerptBytes {
			b = b[:excerptBytes]
		}
		return strings.ToValidUTF8(string(b), "�")
	}
	return fmt.Sprintf("stdout %s\nstderr %s", head(o.stdout), head(o.stderr))
}

func (a callArgs) closedOutput() []string {
	var out []string
	if a.CloseOut {
		out = append(out, streamStdout)
	}
	if a.CloseErr {
		out = append(out, streamStderr)
	}
	return out
}

func checkClose(c *command, a callArgs, inContainer bool) string {
	closed := a.closedOutput()
	if len(closed) == 0 {
		return ""
	}
	keys := "close_" + strings.Join(closed, " and close_")
	switch {
	case !outputClosable:
		return fmt.Sprintf("%s needs a program the driver starts with pipes on Linux or macOS, and this driver runs on %s", keys, runtime.GOOS)
	case inContainer:
		return fmt.Sprintf("%s needs the program's own pipes, and the binding runs command %s in a container, whose engine reads its output: run it on the host or through a wrapper", keys, c.Name)
	case c.Terminal:
		return fmt.Sprintf("command %s runs on a terminal, whose one output can't be closed apart; %s is for a command that runs with pipes", c.Name, keys)
	case c.RPC != "" && a.CloseOut:
		return fmt.Sprintf("command %s speaks JSON-RPC on its stdout, so close_stdout can't close it", c.Name)
	}
	return ""
}
