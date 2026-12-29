package gitrepo

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

type blobReader struct {
	cmd    *exec.Cmd
	until  *interrupt
	stdin  io.WriteCloser
	out    *bufio.Reader
	stderr *lockedBuffer
	failed error
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

func startBlobReader(dir string, until *interrupt) (*blobReader, error) {
	git, err := programFor(until, "cat-file")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(git, "-C", dir, "-c", "core.quotePath=false", "cat-file", "--batch")
	cmd.Env = cleanEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	return &blobReader{cmd: cmd, until: until, stdin: stdin, out: bufio.NewReader(stdout), stderr: stderr}, nil
}

func (b *blobReader) read(oid string) ([]byte, error) {
	if b.failed != nil {
		return nil, b.failed
	}
	_, ended := b.until.watch(b.cmd.Process, "cat-file")
	data, err := b.next(oid)
	ended()
	if hung := b.until.stopped(); err != nil && hung != nil {
		b.failed = hung
		return nil, hung
	}
	var gone *objectError
	if errors.As(err, &gone) && b.stderr.String() == "" {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	if err != nil {
		if msg := b.stderr.String(); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		b.failed = fmt.Errorf("git cat-file: %w", err)
		return nil, b.failed
	}
	if msg := b.stderr.String(); msg != "" {
		b.failed = fmt.Errorf("git cat-file wrote to stderr: %s", msg)
		return nil, b.failed
	}
	return data, nil
}

type objectError struct{ msg string }

func (e *objectError) Error() string { return e.msg }

func (b *blobReader) next(oid string) ([]byte, error) {
	if _, err := io.WriteString(b.stdin, oid+"\n"); err != nil {
		return nil, err
	}
	header, err := b.out.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("reading the header for %s: %w", oid, err)
	}
	f := strings.Fields(header)
	switch {
	case len(f) == 2 && f[0] == oid && f[1] == "missing":
		return nil, &objectError{oid + ": no such object"}
	case len(f) != 3 || f[0] != oid:
		return nil, fmt.Errorf("unexpected header %q for %s", strings.TrimSpace(header), oid)
	}
	size, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || size < 0 {
		return nil, fmt.Errorf("unexpected size in header %q for %s", strings.TrimSpace(header), oid)
	}
	if f[1] != "blob" {
		if _, err := b.out.Discard(int(size)); err != nil {
			return nil, fmt.Errorf("reading %s: %w", oid, err)
		}
		if end, err := b.out.ReadByte(); err != nil || end != '\n' {
			return nil, fmt.Errorf("%s isn't followed by a newline", oid)
		}
		return nil, &objectError{fmt.Sprintf("%s is a %s, not a blob", oid, f[1])}
	}
	data := make([]byte, size+1)
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, fmt.Errorf("reading %s: %w", oid, err)
	}
	if data[size] != '\n' {
		return nil, fmt.Errorf("%s isn't followed by a newline", oid)
	}
	return data[:size], nil
}

func (b *blobReader) close() error {
	if b.failed != nil {
		if err := b.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("stopping git cat-file after %w: %w", b.failed, err)
		}
		if b.until.stopped() != nil {
			return nil
		}
		if err := b.cmd.Wait(); err != nil && b.cmd.ProcessState == nil {
			return fmt.Errorf("waiting for git cat-file: %w", err)
		}
		return nil
	}
	if err := b.stdin.Close(); err != nil {
		return fmt.Errorf("closing git cat-file's input: %w", err)
	}
	if err := b.until.wait(b.cmd, "cat-file"); err != nil {
		if msg := b.stderr.String(); msg != "" {
			return fmt.Errorf("git cat-file: %w: %s", err, msg)
		}
		return fmt.Errorf("git cat-file: %w", err)
	}
	return nil
}
