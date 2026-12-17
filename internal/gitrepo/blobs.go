package gitrepo

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"proctor/internal/toolpath"
)

type blobReader struct {
	cmd    *exec.Cmd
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

func startBlobReader(dir string) (*blobReader, error) {
	git, err := toolpath.Look("git")
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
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
	return &blobReader{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout), stderr: stderr}, nil
}

func (b *blobReader) read(oid string) ([]byte, error) {
	if b.failed != nil {
		return nil, b.failed
	}
	data, err := b.next(oid)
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
		return nil, fmt.Errorf("%s: no such object", oid)
	case len(f) != 3 || f[0] != oid:
		return nil, fmt.Errorf("unexpected header %q for %s", strings.TrimSpace(header), oid)
	case f[1] != "blob":
		return nil, fmt.Errorf("%s is a %s, not a blob", oid, f[1])
	}
	size, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || size < 0 {
		return nil, fmt.Errorf("unexpected size in header %q for %s", strings.TrimSpace(header), oid)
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

func (b *blobReader) close() {
	_ = b.stdin.Close()
	_ = b.cmd.Wait()
}
