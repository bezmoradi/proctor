package compose

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	defaultDeadline     = 10 * time.Second
	clientGrace         = 3 * time.Second
	excerptBytes        = 1 << 10
	requestExcerptBytes = 4 << 10
)

var operations = []string{OpRun, OpStart, OpOutput, OpSignal}

type proc struct {
	id      string
	d       *Driver
	j       *job
	svc     *service
	name    string
	dir     string
	cmd     *exec.Cmd
	stdout  *capture
	stderr  *capture
	logw    *logWriter
	began   time.Time
	waited  chan struct{}
	stopped chan struct{}
	timer   chan struct{}
	stopMu  sync.Once

	mu       sync.Mutex
	timedOut bool
	termed   bool
	killed   bool
	killErr  error
	grace    time.Duration

	finishMu sync.Mutex
	done     *outcome
	failed   error
}

type callArgs struct {
	Job   string   `json:"job"`
	Args  []string `json:"args"`
	Stdin *string  `json:"stdin"`
}

type outcome struct {
	folder      string
	outputs     []map[string]any
	uncopied    bool
	exitCode    int
	image       string
	duration    time.Duration
	timedOut    bool
	termed      bool
	killed      bool
	oomKilled   bool
	grace       time.Duration
	stdout      []byte
	stderr      []byte
	stdoutTotal int64
	stderrTotal int64
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.conn == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the compose driver has no connection")
	}
	if p.Credential != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no credential", p.Op)
	}
	switch p.Op {
	case OpRun:
		return d.callRun(ctx, p)
	case OpStart:
		return d.callStart(ctx, p)
	case OpOutput, OpSignal:
		return d.callProcess(ctx, p)
	}
	return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "unknown operation %q; the compose driver has %s", p.Op, strings.Join(operations, ", "))
}

type prepared struct {
	j     *job
	svc   *service
	a     callArgs
	args  []string
	stdin string
}

func (d *Driver) prepare(p protocol.CallParams) (prepared, error) {
	if p.Handle != "" {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no handle", p.Op)
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v", p.Op, err)
	}
	j := d.jobs[a.Job]
	switch {
	case j == nil:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "job %q isn't declared in the compose driver's policy (%s)", a.Job, argsRule)
	case len(a.Args) > j.ExtraArgs:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "job %s takes at most %s from a step, not %d (%s)", j.Name, plural.Count(j.ExtraArgs, "argument"), len(a.Args), argsRule)
	case a.Stdin != nil && len(*a.Stdin) > stdinLimit:
		return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "stdin holds %d bytes; at most %d are allowed (%s)", len(*a.Stdin), stdinLimit, argsRule)
	}
	for _, s := range a.Args {
		if strings.ContainsRune(s, 0) {
			return prepared{}, protocol.Lastingf(protocol.CauseInvalidRequest, "an argument holds a NUL character (%s)", argsRule)
		}
	}
	pr := prepared{j: j, svc: d.services[j.Service], a: a, args: append(append([]string{}, j.Args...), a.Args...)}
	if a.Stdin != nil {
		pr.stdin = *a.Stdin
	}
	return pr, nil
}

func (d *Driver) callRun(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	pr, err := d.prepare(p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	j := pr.j
	limit, deadline := defaultDeadline, defaultDeadline
	if p.DeadlineMS > 0 {
		deadline = time.Duration(p.DeadlineMS) * time.Millisecond
	}
	if dl, ok := ctx.Deadline(); ok {
		limit = time.Until(dl)
	}
	if j.limit > 0 && j.limit < limit {
		limit = j.limit
	}
	proc, err := d.launch(pr)
	if err != nil {
		return protocol.CallResult{}, err
	}
	defer proc.remove()
	whole := deadline
	if j.limit > 0 {
		whole = min(whole, j.limit)
	}
	go proc.deadline(limit, min(j.grace, whole/2))
	<-proc.waited
	out, err := proc.finish(ctx)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact := map[string]any{
		"job":         j.Name,
		"service":     pr.svc.name,
		"image":       out.image,
		"exit_code":   out.exitCode,
		"duration_ms": out.duration.Milliseconds(),
		"timed_out":   out.timedOut,
		"killed":      out.killed,
		"oom_killed":  out.oomKilled,
	}
	addStreams(fact, out.stdout, out.stdoutTotal, out.stderr, out.stderrTotal, true)
	out.addOutputs(fact)
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         summary(j, out, deadline),
		RequestExcerpt:  requestExcerpt(pr.svc.name, pr.args, pr.a.Stdin),
		ResponseExcerpt: responseExcerpt(out),
		DurationMS:      out.duration.Milliseconds(),
	}}, nil
}

func (d *Driver) launch(pr prepared) (*proc, error) {
	j, svc := pr.j, pr.svc
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	name := containerPrefix + hex.EncodeToString(b)
	if err := d.watch(name); err != nil {
		return nil, protocol.Errorf(protocol.CauseDriverFailed, "cannot start the process that removes the job's container and folder if the driver is stopped: %v", err)
	}
	dir := jobDir(name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, protocol.Errorf(protocol.CauseDriverFailed, "cannot make a folder for the job's Compose file: %v", err)
	}
	data, err := svc.runFile(d.conn.project, j.Name)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "job.json"), data, 0o600)
	}
	if err != nil {
		return nil, protocol.Errorf(protocol.CauseDriverFailed, "cannot write the job's Compose file: %v", errors.Join(err, os.RemoveAll(dir)))
	}
	argv := []string{"compose", "--project-name", d.conn.project, "--file", filepath.Join(dir, "job.json"), "--project-directory", d.conn.dir, "--progress", "quiet", "run", "-T", "--interactive=" + strconv.FormatBool(pr.stdin != ""), "--no-deps", "--name", name, svc.name}
	argv = append(argv, pr.args...)
	cmd := exec.Command(d.docker, argv...)
	cmd.Env = d.conn.configEnv(d.docker)
	cmd.Dir = "/"
	if pr.stdin != "" {
		cmd.Stdin = strings.NewReader(pr.stdin)
	}
	cmd.WaitDelay = time.Second
	ownGroup(cmd)
	p := &proc{d: d, j: j, svc: svc, name: name, dir: dir, cmd: cmd, stdout: &capture{}, stderr: &capture{}, waited: make(chan struct{}), stopped: make(chan struct{}), timer: make(chan struct{})}
	if d.conn.appLog != "" {
		p.logw = &logWriter{path: d.conn.appLog, level: j.LogLevel, service: svc.name}
		p.stderr.tee = p.logw
	}
	cmd.Stdout, cmd.Stderr = p.stdout, p.stderr
	p.began = time.Now()
	if err := cmd.Start(); err != nil {
		return nil, protocol.Errorf(protocol.CauseQueryError, "job %s: cannot start docker compose run: %v", j.Name, errors.Join(err, os.RemoveAll(dir)))
	}
	go func() {
		_ = cmd.Wait()
		close(p.waited)
	}()
	return p, nil
}

func (p *proc) deadline(limit, grace time.Duration) {
	defer close(p.timer)
	termGrace := min(grace, max(limit, 0))
	timer := time.NewTimer(max(limit-termGrace, 0))
	defer timer.Stop()
	select {
	case <-p.waited:
		return
	case <-p.stopped:
		return
	case <-timer.C:
	}
	if termGrace > 0 {
		if err := quick(p.d.docker, "kill", "--signal", p.stopSignal(), p.name); err != nil && p.ended() {
			p.reap()
			return
		}
		p.mu.Lock()
		p.timedOut, p.termed, p.grace = true, true, termGrace
		p.mu.Unlock()
		hard := time.NewTimer(termGrace)
		defer hard.Stop()
		select {
		case <-p.waited:
			return
		case <-p.stopped:
			return
		case <-hard.C:
		}
	}
	if p.exited() {
		return
	}
	err := quick(p.d.docker, "kill", p.name)
	if err == nil || !p.ended() {
		p.mu.Lock()
		p.timedOut, p.grace = true, termGrace
		p.killed, p.killErr = err == nil, err
		p.mu.Unlock()
	}
	p.reap()
}

func (p *proc) stopSignal() string {
	if p.svc.stop != "" {
		return p.svc.stop
	}
	return "TERM"
}

func (p *proc) reap() bool {
	client := time.NewTimer(clientGrace)
	defer client.Stop()
	select {
	case <-p.waited:
		return true
	case <-client.C:
	}
	killGroup(p.cmd)
	last := time.NewTimer(clientGrace)
	defer last.Stop()
	select {
	case <-p.waited:
		return true
	case <-last.C:
		return false
	}
}

func (p *proc) exited() bool {
	select {
	case <-p.waited:
		return true
	default:
		return false
	}
}

func (p *proc) ended() bool {
	if p.exited() {
		return true
	}
	st, err := inspect(p.d.docker, p.name)
	return err == nil && !st.running && !st.finished.IsZero()
}

func (p *proc) finish(ctx context.Context) (outcome, error) {
	p.finishMu.Lock()
	defer p.finishMu.Unlock()
	if p.done != nil || p.failed != nil {
		return p.result()
	}
	o, err := p.settle(ctx)
	switch {
	case err == nil:
		p.done = &o
	case ctx.Err() == nil:
		p.failed = err
	}
	return o, err
}

func (p *proc) result() (outcome, error) {
	if p.failed != nil {
		return outcome{}, p.failed
	}
	return *p.done, nil
}

func (p *proc) settle(ctx context.Context) (outcome, error) {
	<-p.timer
	if p.logw != nil {
		p.logw.flush()
	}
	p.mu.Lock()
	o := outcome{timedOut: p.timedOut, termed: p.termed, killed: p.killed, grace: p.grace}
	killErr := p.killErr
	p.mu.Unlock()
	o.stdout, o.stdoutTotal = p.stdout.result()
	o.stderr, o.stderrTotal = p.stderr.result()
	st, err := inspect(p.d.docker, p.name)
	switch {
	case errors.Is(err, errNoContainer):
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: docker compose run started no container: %s", p.j.Name, lastLine(string(o.stderr), err.Error()))
	case err != nil:
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container can't be inspected: %v", p.j.Name, err)
	case st.running && killErr != nil:
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container still runs at its limit, since it couldn't be killed: %v", p.j.Name, killErr)
	case st.running:
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its docker compose run client ended, but its container still runs", p.j.Name)
	}
	if st.started.IsZero() {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container was created but never started: %s", p.j.Name, lastLine(st.err+"\n"+string(o.stderr), "Docker gave no reason"))
	}
	if p.svc.pin != "" && st.image != p.svc.pin {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container ran image %s, not %s, the image the binding pins", p.j.Name, st.image, p.svc.pin)
	}
	o.exitCode, o.image, o.oomKilled = st.exitCode, st.image, st.oom
	if o.exitCode != 0 && o.stderrTotal <= streamLimit && len(o.stderr) > 0 && o.stderr[len(o.stderr)-1] == '\n' {
		o.stderr, o.stderrTotal = o.stderr[:len(o.stderr)-1], o.stderrTotal-1
	}
	o.duration = time.Since(p.began)
	if !st.finished.IsZero() && st.finished.After(st.started) {
		o.duration = st.finished.Sub(st.started)
	}
	if o.timedOut && ctx.Err() != nil {
		o.uncopied = len(p.j.Outputs) > 0
		return o, nil
	}
	if o.folder, o.outputs, err = p.copyOutputs(ctx); err != nil {
		return outcome{}, err
	}
	return o, nil
}

func (p *proc) remove() {
	p.sayIfLeft("container "+p.name, quick(p.d.docker, "rm", "--force", "--volumes", p.name))
	p.sayIfLeft("folder "+p.dir, os.RemoveAll(p.dir))
}

func (p *proc) sayIfLeft(what string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "compose: job %s: its %s couldn't be removed: %v; the driver's watcher removes it when the driver ends\n", p.j.Name, what, err)
	}
}

type state struct {
	exitCode int
	image    string
	oom      bool
	running  bool
	err      string
	started  time.Time
	finished time.Time
}

const noSuchContainer = "No such container"

var errNoContainer = errors.New("there is no such container")

func inspect(docker, name string) (state, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	out, err := dockerRun(ctx, docker, dockerEnv(docker), "container", "inspect", "--format", "{{json .State}} {{json .Image}}", name)
	if err != nil {
		if strings.Contains(err.Error(), noSuchContainer) {
			return state{}, fmt.Errorf("%w: %v", errNoContainer, err)
		}
		return state{}, err
	}
	raw, img, ok := strings.Cut(strings.TrimSpace(string(out)), "} ")
	if !ok {
		return state{}, errors.New("docker inspect printed something unexpected")
	}
	var s struct {
		ExitCode   int    `json:"ExitCode"`
		Running    bool   `json:"Running"`
		OOMKilled  bool   `json:"OOMKilled"`
		Error      string `json:"Error"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
	}
	if err := json.Unmarshal([]byte(raw+"}"), &s); err != nil {
		return state{}, err
	}
	var image string
	if err := json.Unmarshal([]byte(img), &image); err != nil {
		return state{}, err
	}
	st := state{exitCode: s.ExitCode, image: image, oom: s.OOMKilled, running: s.Running, err: s.Error}
	st.started = dockerTime(s.StartedAt)
	st.finished = dockerTime(s.FinishedAt)
	return st, nil
}

func dockerTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

type capture struct {
	mu    sync.Mutex
	buf   []byte
	total int64
	tee   io.Writer
}

func (c *capture) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += int64(len(b))
	if room := streamLimit - len(c.buf); room > 0 {
		c.buf = append(c.buf, b[:min(len(b), room)]...)
	}
	if c.tee != nil {
		_, _ = c.tee.Write(b)
	}
	return len(b), nil
}

func (c *capture) result() ([]byte, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf, c.total
}

func summary(j *job, o outcome, deadline time.Duration) string {
	s := fmt.Sprintf("job %s exited %d in %d ms", j.Name, o.exitCode, o.duration.Milliseconds())
	if o.oomKilled {
		s += ", stopped by the kernel for running out of memory"
	}
	if o.timedOut {
		limit, advice := fmt.Sprintf("the step's deadline of %s", duration.Format(deadline)), "set a longer timeout on the step, or give the job a timeout in the compose driver's policy in proctor.yaml, which steps without a timeout of their own then wait for"
		switch {
		case j.limit > 0 && j.limit <= deadline:
			limit, advice = fmt.Sprintf("the job's timeout of %s", duration.Format(j.limit)), "raise its timeout in the compose driver's policy in proctor.yaml"
		case j.limit > 0:
			advice = fmt.Sprintf("set a longer timeout on the step, up to the job's timeout of %s, or remove it to wait that long", duration.Format(j.limit))
		}
		how := "was killed at " + limit
		switch {
		case o.termed && o.killed:
			how = fmt.Sprintf("got its stop signal %s before %s, its grace, and was killed at that limit, still running", duration.Format(o.grace.Round(time.Millisecond)), limit)
		case o.termed:
			how = fmt.Sprintf("got its stop signal %s before %s, its grace, and ended within it, exit code %d", duration.Format(o.grace.Round(time.Millisecond)), limit, o.exitCode)
		}
		s = fmt.Sprintf("job %s %s, after %d ms; its container was removed; to give it longer, %s", j.Name, how, o.duration.Milliseconds(), advice)
	}
	if o.uncopied {
		s += "; the deadline left no time to copy its outputs"
	}
	if o.stdoutTotal > streamLimit || o.stderrTotal > streamLimit {
		s += "; output past 1 MiB was cut"
	}
	return s
}

func requestExcerpt(service string, args []string, stdin *string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = strconv.Quote(a)
	}
	list := strings.Join(quoted, " ")
	if len(list) > requestExcerptBytes {
		n := requestExcerptBytes
		for n > 0 && !utf8.RuneStart(list[n]) {
			n--
		}
		list = fmt.Sprintf("%s… [%d more bytes]", list[:n], len(list)-n)
	}
	s := "compose run " + service
	if list != "" {
		s += " " + list
	}
	if stdin != nil {
		s += fmt.Sprintf(" with %d bytes on stdin", len(*stdin))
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
