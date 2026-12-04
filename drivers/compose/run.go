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
)

const (
	defaultDeadline     = 10 * time.Second
	clientGrace         = 3 * time.Second
	excerptBytes        = 1 << 10
	requestExcerptBytes = 4 << 10
)

type callArgs struct {
	Job   string   `json:"job"`
	Args  []string `json:"args"`
	Stdin *string  `json:"stdin"`
}

type outcome struct {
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
	switch {
	case p.Op != OpRun:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "unknown operation %q; the compose driver has %s", p.Op, OpRun)
	case p.Credential != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no credential", p.Op)
	case p.Handle != "":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s takes no handle", p.Op)
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with: %v", p.Op, err)
	}
	j := d.jobs[a.Job]
	switch {
	case j == nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "job %q isn't declared in the compose driver's policy (%s)", a.Job, argsRule)
	case len(a.Args) > j.ExtraArgs:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "job %s takes at most %d arguments from a step, not %d (%s)", j.Name, j.ExtraArgs, len(a.Args), argsRule)
	case a.Stdin != nil && len(*a.Stdin) > stdinLimit:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "stdin holds %d bytes; at most %d are allowed (%s)", len(*a.Stdin), stdinLimit, argsRule)
	}
	for _, s := range a.Args {
		if strings.ContainsRune(s, 0) {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "an argument holds a NUL character (%s)", argsRule)
		}
	}
	svc := d.services[j.Service]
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
	args := append(append([]string{}, j.Args...), a.Args...)
	stdin := ""
	if a.Stdin != nil {
		stdin = *a.Stdin
	}
	out, err := d.execute(ctx, j, svc, args, stdin, limit)
	if err != nil {
		return protocol.CallResult{}, err
	}
	fact := map[string]any{
		"job":         j.Name,
		"service":     svc.name,
		"image":       out.image,
		"exit_code":   out.exitCode,
		"duration_ms": out.duration.Milliseconds(),
		"timed_out":   out.timedOut,
		"killed":      out.killed,
		"oom_killed":  out.oomKilled,
	}
	addStreams(fact, out.stdout, out.stdoutTotal, out.stderr, out.stderrTotal)
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:         summary(j, out, deadline),
		RequestExcerpt:  requestExcerpt(svc.name, args, a.Stdin),
		ResponseExcerpt: responseExcerpt(out),
		DurationMS:      out.duration.Milliseconds(),
	}}, nil
}

func (d *Driver) execute(ctx context.Context, j *job, svc *service, args []string, stdin string, limit time.Duration) (outcome, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return outcome{}, err
	}
	name := containerPrefix + hex.EncodeToString(b)
	dir, err := os.MkdirTemp("", "proctor-compose-")
	if err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "cannot make a folder for the job's Compose file: %v", err)
	}
	defer os.RemoveAll(dir)
	data, err := svc.runFile(d.conn.project, j.Name)
	if err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "cannot write the job's Compose file: %v", err)
	}
	file := filepath.Join(dir, "job.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "cannot write the job's Compose file: %v", err)
	}
	if err := d.watch(name); err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseDriverFailed, "cannot start the process that removes the job's container if the driver is stopped: %v", err)
	}
	defer func() { _ = quick(d.docker, "rm", "--force", name) }()
	argv := []string{"compose", "--project-name", d.conn.project, "--file", file, "--project-directory", d.conn.dir, "--progress", "quiet", "run", "-T", "--no-deps", "--name", name, svc.name}
	argv = append(argv, args...)
	cmd := exec.Command(d.docker, argv...)
	cmd.Env = dockerEnv(d.docker)
	cmd.Dir = "/"
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = time.Second
	ownGroup(cmd)
	stdout := &capture{}
	stderr := &capture{}
	var logw *logWriter
	if d.conn.appLog != "" {
		logw = &logWriter{path: d.conn.appLog, level: j.LogLevel, service: svc.name}
		stderr.tee = logw
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: cannot start docker compose run: %v", j.Name, err)
	}
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	termGrace := min(j.grace, max(limit, 0)/2)
	timer := time.NewTimer(max(limit-termGrace, 0))
	defer timer.Stop()
	o := outcome{grace: termGrace}
	select {
	case <-waited:
	case <-timer.C:
		o.timedOut = true
		if termGrace > 0 {
			o.termed = true
			signal := svc.stop
			if signal == "" {
				signal = "TERM"
			}
			_ = quick(d.docker, "kill", "--signal", signal, name)
			hard := time.NewTimer(termGrace)
			select {
			case <-waited:
			case <-hard.C:
			}
			hard.Stop()
		}
		select {
		case <-waited:
		default:
			o.killed = quick(d.docker, "kill", name) == nil
			client := time.NewTimer(clientGrace)
			select {
			case <-waited:
			case <-client.C:
				killGroup(cmd)
				<-waited
			}
			client.Stop()
		}
	}
	if logw != nil {
		logw.flush()
	}
	o.stdout, o.stdoutTotal = stdout.result()
	o.stderr, o.stderrTotal = stderr.result()
	st, err := inspect(d.docker, name)
	if err != nil {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: docker compose run started no container: %s", j.Name, lastLine(string(o.stderr), err.Error()))
	}
	if st.started.IsZero() {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container was created but never started: %s", j.Name, lastLine(st.err+"\n"+string(o.stderr), "Docker gave no reason"))
	}
	if svc.pin != "" && st.image != svc.pin {
		return outcome{}, protocol.Errorf(protocol.CauseQueryError, "job %s: its container ran image %s, not %s, the image the binding pins", j.Name, st.image, svc.pin)
	}
	o.exitCode, o.image, o.oomKilled = st.exitCode, st.image, st.oom
	if o.exitCode != 0 && o.stderrTotal <= streamLimit && len(o.stderr) > 0 && o.stderr[len(o.stderr)-1] == '\n' {
		o.stderr, o.stderrTotal = o.stderr[:len(o.stderr)-1], o.stderrTotal-1
	}
	o.duration = time.Since(start)
	if !st.finished.IsZero() && st.finished.After(st.started) {
		o.duration = st.finished.Sub(st.started)
	}
	return o, nil
}

type state struct {
	exitCode int
	image    string
	oom      bool
	err      string
	started  time.Time
	finished time.Time
}

func inspect(docker, name string) (state, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	out, err := dockerRun(ctx, docker, dockerEnv(docker), "container", "inspect", "--format", "{{json .State}} {{json .Image}}", name)
	if err != nil {
		return state{}, err
	}
	raw, img, ok := strings.Cut(strings.TrimSpace(string(out)), "} ")
	if !ok {
		return state{}, errors.New("docker inspect printed something unexpected")
	}
	var s struct {
		ExitCode   int    `json:"ExitCode"`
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
	st := state{exitCode: s.ExitCode, image: image, oom: s.OOMKilled, err: s.Error}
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
		limit, advice := fmt.Sprintf("the step's deadline of %s", deadline), "set a longer timeout on the step, or give the job a timeout in the compose driver's policy in proctor.yaml, which steps without a timeout of their own then wait for"
		switch {
		case j.limit > 0 && j.limit <= deadline:
			limit, advice = fmt.Sprintf("the job's timeout of %s", j.limit), "raise its timeout in the compose driver's policy in proctor.yaml"
		case j.limit > 0:
			advice = fmt.Sprintf("set a longer timeout on the step, up to the job's timeout of %s, or remove it to wait that long", j.limit)
		}
		how := "was killed at " + limit
		switch {
		case o.termed && o.killed:
			how = fmt.Sprintf("got its stop signal %s before %s, its grace, and was killed at that limit, still running", o.grace.Round(time.Millisecond), limit)
		case o.termed:
			how = fmt.Sprintf("got its stop signal %s before %s, its grace, and ended within it, exit code %d", o.grace.Round(time.Millisecond), limit, o.exitCode)
		}
		s = fmt.Sprintf("job %s %s, after %d ms; its container was removed; to give it longer, %s", j.Name, how, o.duration.Milliseconds(), advice)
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
