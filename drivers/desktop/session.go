package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	startTimeout  = 15 * time.Second
	pingTimeout   = 5 * time.Second
	defaultBudget = time.Minute
	stopGrace     = time.Second
	drainGrace    = 200 * time.Millisecond
	answerMargin  = 300 * time.Millisecond
	minHelperMS   = 50
	maxAnswer     = protocol.MaxMessage
	stderrTail    = 2048
	loader        = "import sys;n=int(sys.stdin.buffer.readline());exec(compile(sys.stdin.buffer.read(n),'proctor-desktop-helper','exec'))"
)

type answer struct {
	line []byte
	err  error
}

type session struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	answers chan answer
	exited  chan struct{}
	tail    *tailBuffer
	next    int
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if len(t.buf) > stderrTail {
		t.buf = t.buf[len(t.buf)-stderrTail:]
	}
	_, _ = os.Stderr.Write(b)
	return len(b), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.buf), "?"))
}

func startSession(ctx context.Context, w *wrapper, helper []byte) (*session, error) {
	if err := w.unchanged(); err != nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%v", err)
	}
	argv := append(append([]string{}, w.args...), "python3", "-u", "-c", loader)
	cmd := exec.Command(w.path, argv...)
	cmd.Env = os.Environ()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, written, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = written
	s := &session{cmd: cmd, stdin: stdin, answers: make(chan answer, 1), exited: make(chan struct{}), tail: &tailBuffer{}}
	cmd.Stderr = s.tail
	err = cmd.Start()
	_ = written.Close()
	if err != nil {
		_ = stdout.Close()
		return nil, protocol.Errorf(protocol.CauseUnreachable, "the wrapper %s can't start: %v; check that the wrapper is there and executable (%s)", w.path, err, SessionRule)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		s.read(stdout)
	}()
	go func() {
		_ = cmd.Wait()
		select {
		case <-drained:
		case <-time.After(drainGrace):
		}
		_ = stdout.Close()
		close(s.exited)
	}()
	payload := append([]byte(fmt.Sprintf("%d\n", len(helper))), helper...)
	if _, err := stdin.Write(payload); err != nil {
		s.kill()
		return nil, s.ended(w, "while the driver sent it the helper")
	}
	sctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	select {
	case a, ok := <-s.answers:
		if !ok || a.err != nil {
			s.kill()
			return nil, s.ended(w, "before the helper answered")
		}
		var hello struct {
			ID int  `json:"id"`
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(a.line, &hello); err != nil || hello.ID != 0 || !hello.OK {
			s.kill()
			return nil, protocol.Errorf(protocol.CauseUnreadableResponse, "the session through the wrapper %s answered %q instead of the helper's greeting; the wrapper must pass stdin and stdout through unchanged, as docker exec -i does (%s)", w.path, excerpt(a.line), SessionRule)
		}
	case <-sctx.Done():
		s.kill()
		return nil, protocol.Errorf(protocol.CauseUnreachable, "the session through the wrapper %s didn't start the helper in time (the step's deadline, or %s at most)%s; check that the container it names is running and has python3 (%s)", w.path, duration.Format(startTimeout), s.said(), SessionRule)
	}
	return s, nil
}

func (s *session) read(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	defer close(s.answers)
	for {
		line, err := readLine(br)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				s.answers <- answer{err: err}
			}
			return
		}
		s.answers <- answer{line: line}
	}
}

func readLine(br *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		chunk, err := br.ReadSlice('\n')
		out = append(out, chunk...)
		if len(out) > maxAnswer {
			return nil, fmt.Errorf("the helper's answer is over %d bytes", maxAnswer)
		}
		switch {
		case err == nil:
			return out[:len(out)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

func (s *session) said() string {
	if t := s.tail.String(); t != "" {
		return "; it wrote: " + lastLines(t, 3)
	}
	return ""
}

func (s *session) ended(w *wrapper, when string) error {
	select {
	case <-s.exited:
	case <-time.After(stopGrace):
	}
	code := ""
	if st := s.cmd.ProcessState; st != nil {
		code = fmt.Sprintf(" with exit code %d", st.ExitCode())
	}
	return protocol.Errorf(protocol.CauseUnreachable, "the session through the wrapper %s ended%s %s%s; check that the container it names is running and has python3 (%s)", w.describe(), code, when, s.said(), SessionRule)
}

func (s *session) alive() bool {
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

func (s *session) kill() {
	go func() {
		for range s.answers {
		}
	}()
	_ = s.stdin.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	select {
	case <-s.exited:
	case <-time.After(stopGrace):
	}
}

func (s *session) stop(grace time.Duration) {
	_ = s.stdin.Close()
	select {
	case <-s.exited:
		return
	case <-time.After(grace):
	}
	s.kill()
}

type helperError struct {
	cause   string
	message string
}

func (d *Driver) request(ctx context.Context, req map[string]any, limit time.Duration) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess != nil && !d.sess.alive() {
		d.sess = nil
	}
	if d.sess == nil {
		s, err := startSession(ctx, d.wrapper, helperSource)
		if err != nil {
			return nil, err
		}
		d.sess = s
	}
	s := d.sess
	budget := limit
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - answerMargin; left < budget || budget == 0 {
			budget = left
		}
	}
	if budget == 0 {
		budget = defaultBudget
	}
	if budget < minHelperMS*time.Millisecond {
		return nil, protocol.Errorf(protocol.CauseTimeout, "the step's deadline leaves the helper no time to run")
	}
	s.next++
	req["id"] = s.next
	req["deadline_ms"] = budget.Milliseconds()
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		d.sess = nil
		s.kill()
		return nil, s.ended(d.wrapper, "while the driver sent it a request")
	}
	wait := time.NewTimer(budget + answerMargin)
	defer wait.Stop()
	select {
	case a, ok := <-s.answers:
		if !ok || a.err != nil {
			d.sess = nil
			s.kill()
			if ok {
				return nil, protocol.Errorf(protocol.CauseUnreadableResponse, "%v (%s)", a.err, SessionRule)
			}
			return nil, s.ended(d.wrapper, "before it answered")
		}
		var resp struct {
			ID     int    `json:"id"`
			OK     bool   `json:"ok"`
			Result any    `json:"result"`
			Cause  string `json:"cause"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(a.line, &resp); err != nil || resp.ID != s.next {
			d.sess = nil
			s.kill()
			return nil, protocol.Errorf(protocol.CauseUnreadableResponse, "the helper answered %q, not the answer to request %d (%s)", excerpt(a.line), s.next, SessionRule)
		}
		if !resp.OK {
			return nil, &helperError{cause: resp.Cause, message: resp.Error}
		}
		return resp.Result, nil
	case <-wait.C:
	case <-ctx.Done():
	}
	d.sess = nil
	s.kill()
	return nil, protocol.Errorf(protocol.CauseTimeout, "the helper didn't answer before the step's deadline, so the driver ended its session; the next step starts a new one; give a slow step a longer timeout (%s)", SessionRule)
}

func (e *helperError) Error() string {
	return e.message
}

func asProtocol(err error, what string) error {
	if he, ok := errors.AsType[*helperError](err); ok {
		cause := he.cause
		switch cause {
		case protocol.CauseTimeout, protocol.CauseQueryError, protocol.CauseInvalidRequest, protocol.CauseUnreachable:
		default:
			cause = protocol.CauseDriverFailed
		}
		return protocol.Errorf(cause, "%s: %s", what, he.message)
	}
	if pe, ok := errors.AsType[*protocol.Error](err); ok {
		return pe
	}
	return protocol.Errorf(protocol.CauseDriverFailed, "%s: %v", what, err)
}

func excerpt(b []byte) string {
	s := strings.ToValidUTF8(string(b), "?")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

func decodeAnswer(in any, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
