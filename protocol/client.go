package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	StderrLimit = 1 << 20
	closeGrace  = 2 * time.Second
	stacksWait  = 2 * time.Second
	stacksStart = "SIGQUIT: quit"
)

var (
	ErrTimeout      = errors.New("the driver did not answer before the deadline")
	ErrDriverFailed = errors.New("the driver failed")
	ErrUnreadable   = errors.New("the driver's answer can't be read")
)

type Client struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	lines    chan []byte
	readErr  error
	stop     chan struct{}
	stopOnce sync.Once
	exited   chan struct{}
	waitErr  error
	stderr   *tail
	nextID   int
	broken   *Error
	closed   bool
	grace    time.Duration
	running  func(pid int) string
	savedIn  func(method string) string
	load     func() string
}

func Start(ctx context.Context, path string, args []string, env []string) (*Client, error) {
	return StartIn(ctx, "", path, args, env)
}

func StartIn(ctx context.Context, dir, path string, args []string, env []string) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = append([]string{}, env...)
	cmd.WaitDelay = closeGrace
	ownSession(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &Client{
		cmd:    cmd,
		stdin:  stdin,
		lines:  make(chan []byte),
		stop:   make(chan struct{}),
		exited: make(chan struct{}),
		stderr: &tail{limit: StderrLimit},
		grace:  closeGrace,
	}
	cmd.Stderr = c.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		c.read(stdout)
	}()
	go func() {
		<-readDone
		c.waitErr = cmd.Wait()
		close(c.exited)
	}()
	return c, nil
}

func (c *Client) read(stdout io.Reader) {
	defer close(c.lines)
	br := newReader(stdout)
	for {
		line, err := readLine(br)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.readErr = err
			}
			return
		}
		select {
		case c.lines <- line:
		case <-c.stop:
			return
		}
	}
}

func (c *Client) Call(ctx context.Context, method string, params any, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.call(ctx, method, params, result)
}

func (c *Client) call(ctx context.Context, method string, params any, result any) error {
	if c.broken != nil {
		return c.broken
	}
	if params == nil {
		params = Empty{}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return &Error{Code: CodeInvalidParams, Message: fmt.Sprintf("cannot encode the %q request's params: %v", method, err), Data: ErrorData{Cause: CauseInvalidRequest}}
	}
	c.nextID++
	id := c.nextID
	b, err := json.Marshal(Request{JSONRPC: JSONRPC, ID: id, Method: method, Params: raw})
	if err != nil {
		return &Error{Code: CodeInvalidParams, Message: fmt.Sprintf("cannot encode the %q request: %v", method, err), Data: ErrorData{Cause: CauseInvalidRequest}}
	}
	if len(b) > MaxMessage {
		return &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("the %q request is larger than 16 MiB", method), Data: ErrorData{Cause: CauseInvalidRequest}}
	}
	b = append(b, '\n')
	written := make(chan error, 1)
	go func() {
		_, err := c.stdin.Write(b)
		written <- err
	}()
	select {
	case err := <-written:
		if err != nil {
			return c.fail("cannot send the %q request to the driver: %v%s", method, err, c.exitDetail())
		}
	case <-ctx.Done():
		return c.expire(ctx, method)
	}
	select {
	case line, ok := <-c.lines:
		if !ok {
			if errors.Is(c.readErr, errTooLarge) {
				return c.fail("the driver's answer to its %q request is larger than 16 MiB", method)
			}
			return c.fail("the driver stopped before answering its %q request%s", method, c.exitDetail())
		}
		return c.answer(line, id, method, result)
	case <-ctx.Done():
		return c.expire(ctx, method)
	}
}

func (c *Client) answer(line []byte, id int, method string, result any) error {
	env, err := envelope(line, "jsonrpc", "id", "result", "error")
	if err != nil {
		return c.fail("unreadable answer to the %q request: %v", method, err)
	}
	got, err := messageID(env)
	if err != nil {
		return c.fail("unreadable answer to the %q request: %v", method, err)
	}
	if got != id {
		return c.fail("the answer to the %q request has id %d, expected %d", method, got, id)
	}
	hasResult, hasError := present(env["result"]), present(env["error"])
	if hasResult == hasError {
		return c.fail("the answer to the %q request must have exactly one of result and error", method)
	}
	if hasError {
		var e Error
		if err := decodeStrict(env["error"], &e); err != nil {
			return c.fail("unreadable error in the answer to the %q request: %v", method, err)
		}
		if !slices.Contains(Causes, e.Data.Cause) {
			e.Message = fmt.Sprintf("the driver reported unknown cause %q: %s", e.Data.Cause, e.Message)
			e.Data.Cause = CauseDriverFailed
		}
		return &e
	}
	if result == nil {
		return nil
	}
	if err := decodeStrict(env["result"], result); err != nil {
		return &Error{Code: CodeOperationFailed, Message: fmt.Sprintf("unreadable result of the %q request: %v", method, err), Data: ErrorData{Cause: CauseDriverFailed}, local: errors.Join(ErrDriverFailed, ErrUnreadable)}
	}
	return nil
}

func (c *Client) ExplainSilence(running func(pid int) string, savedIn func(method string) string, load func() string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running, c.savedIn, c.load = running, savedIn, load
}

func (c *Client) silence(method string) string {
	if c.running == nil {
		return ""
	}
	load, place := c.load(), c.savedIn(method)
	if place == "" {
		return load
	}
	c.stderr.note(fmt.Sprintf("proctor: the driver didn't answer its %q request; %s", method, c.running(c.cmd.Process.Pid)))
	before := bytes.Count(c.stderr.bytes(), []byte(stacksStart))
	c.stopOnce.Do(func() { close(c.stop) })
	printStacks(c.cmd)
	select {
	case <-c.exited:
	case <-time.After(stacksWait):
	}
	if bytes.Count(c.stderr.bytes(), []byte(stacksStart)) == before {
		c.stderr.note("proctor: the driver printed no goroutine stacks within " + duration.Format(stacksWait))
		return load + "; " + place + " says what it was running"
	}
	return load + "; " + place + " says what it was running and has its goroutine stacks"
}

func (c *Client) expire(ctx context.Context, method string) error {
	late := errors.Is(ctx.Err(), context.DeadlineExceeded)
	saved := ""
	if late {
		saved = c.silence(method)
	}
	c.kill()
	if late {
		c.broken = &Error{Code: CodeOperationFailed, Message: fmt.Sprintf("the driver was stopped after it didn't answer its %q request before the deadline", method), Data: ErrorData{Cause: CauseDriverFailed}, local: ErrDriverFailed}
		return &Error{Code: CodeOperationFailed, Message: fmt.Sprintf("the driver didn't answer its %q request before the deadline and was stopped%s", method, saved), Data: ErrorData{Cause: CauseTimeout}, local: ErrTimeout}
	}
	c.broken = &Error{Code: CodeOperationFailed, Message: fmt.Sprintf("the driver was stopped because its %q request was cancelled", method), Data: ErrorData{Cause: CauseDriverFailed}, local: errors.Join(ErrDriverFailed, ctx.Err())}
	return c.broken
}

func (c *Client) fail(format string, args ...any) error {
	c.hangUp()
	c.awaitExit()
	c.kill()
	c.broken = &Error{Code: CodeOperationFailed, Message: fmt.Sprintf(format, args...), Data: ErrorData{Cause: CauseDriverFailed}, local: ErrDriverFailed}
	return c.broken
}

func (c *Client) hangUp() {
	c.stopOnce.Do(func() { close(c.stop) })
	_ = c.stdin.Close()
}

func (c *Client) kill() {
	c.hangUp()
	killGroup(c.cmd)
}

const lastWords = 200 * time.Millisecond

func (c *Client) awaitExit() (exited bool) {
	select {
	case <-c.exited:
		return true
	case <-time.After(lastWords):
		return false
	}
}

func (c *Client) exitDetail() string {
	switch {
	case !c.awaitExit():
		return ""
	case c.waitErr != nil:
		return " (" + c.waitErr.Error() + ")"
	}
	return " (it exited)"
}

func (c *Client) SetCloseGrace(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.grace = d
	}
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	var err error
	if c.broken == nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.grace)
		if err = c.call(ctx, MethodShutdown, Empty{}, nil); err != nil {
			err = fmt.Errorf("the driver didn't answer shutdown: %w", err)
		}
		cancel()
		_ = c.stdin.Close()
		select {
		case <-c.exited:
			if err == nil && c.waitErr != nil {
				err = fmt.Errorf("the driver exited after shutdown with %v", c.waitErr)
			}
		case <-time.After(c.grace):
			if err == nil {
				err = fmt.Errorf("the driver didn't exit within %v of shutdown, so Proctor killed it", duration.Format(c.grace))
			}
		}
	}
	c.kill()
	select {
	case <-c.exited:
	case <-time.After(closeGrace):
	}
	if err != nil {
		c.stderr.note("proctor: " + err.Error())
	}
	if c.broken == nil {
		c.broken = &Error{Code: CodeOperationFailed, Message: "the driver was closed", Data: ErrorData{Cause: CauseDriverFailed}, local: ErrDriverFailed}
	}
	return err
}

func (c *Client) Stderr() []byte {
	return c.stderr.bytes()
}

func (c *Client) StderrDropped() int64 {
	return c.stderr.droppedBytes()
}

type tail struct {
	mu      sync.Mutex
	buf     []byte
	limit   int
	dropped int64
	skip    bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.add(p)
	return len(p), nil
}

func (t *tail) note(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.buf); n > 0 && t.buf[n-1] != '\n' {
		line = "\n" + line
	}
	t.skip = false
	t.add([]byte(line + "\n"))
}

func (t *tail) add(p []byte) {
	if t.skip {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			t.dropped += int64(len(p))
			return
		}
		t.dropped += int64(i + 1)
		p = p[i+1:]
		t.skip = false
	}
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.limit; over > 0 {
		i := bytes.IndexByte(t.buf[over:], '\n')
		if i < 0 {
			t.dropped += int64(len(t.buf))
			t.buf = nil
			t.skip = true
			return
		}
		cut := over + i + 1
		t.dropped += int64(cut)
		t.buf = t.buf[cut:]
	}
}

func (t *tail) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

func (t *tail) droppedBytes() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped
}
