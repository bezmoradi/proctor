package fake

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	chunk   = 64 << 10
	sigSize = 4 << 10
)

var (
	errLink    = errors.New("is a symbolic link")
	errNotDir  = errors.New("isn't a folder")
	errChanged = errors.New("changed while the driver opened it")
)

type stepError struct {
	cause string
	msg   string
}

func (e *stepError) Error() string { return e.msg }

func failf(cause, format string, args ...any) error {
	return &stepError{cause: cause, msg: fmt.Sprintf(format, args...)}
}

type index struct {
	ident    fs.FileInfo
	ends     []int64
	scanned  int64
	base     uint64
	resets   []reset
	firstSig string
	lastSig  string
}

type reset struct {
	after uint64
	why   string
}

func (x *index) last() uint64 {
	return x.base + uint64(len(x.ends))
}

func (x *index) lineEnd() int64 {
	if len(x.ends) == 0 {
		return 0
	}
	return x.ends[len(x.ends)-1]
}

func (x *index) lineStart(i int) int64 {
	if i == 0 {
		return 0
	}
	return x.ends[i-1]
}

func (b *book) open() (*os.File, error) {
	vol := filepath.VolumeName(b.dir)
	top := vol + string(filepath.Separator)
	dir, err := os.OpenRoot(top)
	if err != nil {
		return nil, failf(protocol.CauseQueryError, "the file %s: cannot open %s: %v (%s)", b.real, top, pathProblem(err), RuleFile)
	}
	at := top
	if rest := strings.TrimPrefix(b.dir[len(vol):], string(filepath.Separator)); rest != "" {
		for name := range strings.SplitSeq(rest, string(filepath.Separator)) {
			at = filepath.Join(at, name)
			sub, err := descend(dir, name)
			_ = dir.Close()
			if errors.Is(err, fs.ErrNotExist) && b.index.ident == nil {
				return nil, failf(protocol.CauseQueryError, "the file %s doesn't exist: %s, on the way to it, doesn't; nothing wrote it yet, or the path is wrong, and a missing file never reads as one with no entries (%s)", b.real, at, RuleFile)
			}
			if err != nil {
				return nil, failf(protocol.CauseQueryError, "the file %s: %s, on the way to it, %v; the driver opens the file's folder at the real path it had when the driver became ready, without following a link; keep its folder where it was, not moved, replaced or linked, while Proctor runs (%s)", b.real, at, problem(err), RuleFile)
			}
			dir = sub
		}
	}
	defer func() { _ = dir.Close() }()
	fi, err := dir.Lstat(b.name)
	switch {
	case errors.Is(err, fs.ErrNotExist) && b.index.ident == nil:
		return nil, failf(protocol.CauseQueryError, "the file %s doesn't exist; nothing wrote it yet, or the path is wrong, and a missing file never reads as one with no entries (%s)", b.real, RuleFile)
	case errors.Is(err, fs.ErrNotExist):
		return nil, failf(protocol.CauseQueryError, "the file %s is no longer there; whatever writes it must only append to it, never remove or rename it during a run (%s)", b.real, RuleFile)
	case err != nil:
		return nil, failf(protocol.CauseQueryError, "the file %s can't be read: %s (%s)", b.real, pathProblem(err), RuleFile)
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, failf(protocol.CauseUnsupportedResult, "the file %s is now a symbolic link, and the driver never follows one; let the writer append to the file itself (%s)", b.real, RuleFile)
	case !fi.Mode().IsRegular():
		return nil, failf(protocol.CauseUnsupportedResult, "the file %s is no longer a regular file; let the writer append to the file itself (%s)", b.real, RuleFile)
	}
	if n, ok := links(fi); ok && n != 1 {
		return nil, failf(protocol.CauseUnsupportedResult, "the file %s now has %d hard links, so it may share its content with a file elsewhere, and the driver reads only a file with one; give the writer a file of its own (%s)", b.real, n, RuleFile)
	}
	f, err := dir.OpenFile(b.name, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, failf(protocol.CauseQueryError, "the file %s can't be opened: %s (%s)", b.real, pathProblem(err), RuleFile)
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		_ = f.Close()
		return nil, failf(protocol.CauseQueryError, "the file %s changed while the driver opened it; let the writer append to the file, never replace it (%s)", b.real, RuleFile)
	}
	return f, nil
}

func descend(dir *os.Root, name string) (*os.Root, error) {
	fi, err := dir.Lstat(name)
	switch {
	case err != nil:
		return nil, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, errLink
	case !fi.IsDir():
		return nil, errNotDir
	}
	sub, err := dir.OpenRoot(name)
	if err != nil {
		return nil, errChanged
	}
	st, err := sub.Stat(".")
	if err != nil || !os.SameFile(fi, st) {
		_ = sub.Close()
		return nil, errChanged
	}
	return sub, nil
}

func problem(err error) string {
	switch {
	case errors.Is(err, errLink), errors.Is(err, errNotDir), errors.Is(err, errChanged):
		return err.Error()
	}
	return "can't be read: " + pathProblem(err)
}

func signature(f *os.File, start, end int64) (string, error) {
	n := min(end-start, sigSize)
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	sum := sha256.Sum256(buf)
	return fmt.Sprintf("%d:%s", end-start, hex.EncodeToString(sum[:])), nil
}

func (x *index) changed(f *os.File) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	switch {
	case x.ident == nil:
		x.ident = st
		return "", nil
	case !os.SameFile(x.ident, st):
		x.ident = st
		return "replaced by another file", nil
	case st.Size() < x.scanned:
		x.ident = st
		return fmt.Sprintf("truncated (%d bytes, down from %d)", st.Size(), x.scanned), nil
	}
	x.ident = st
	if len(x.ends) == 0 {
		return "", nil
	}
	first, err := signature(f, 0, x.ends[0])
	if err != nil {
		return "", err
	}
	n := len(x.ends) - 1
	last, err := signature(f, x.lineStart(n), x.ends[n])
	if err != nil {
		return "", err
	}
	if first != x.firstSig || last != x.lastSig {
		return "rewritten", nil
	}
	return "", nil
}

func (x *index) update(ctx context.Context, f *os.File) error {
	why, err := x.changed(f)
	if err != nil {
		return err
	}
	if why != "" {
		x.resets = append(x.resets, reset{after: x.last(), why: why})
		x.base = x.last()
		x.ends = nil
		x.scanned = 0
		x.firstSig, x.lastSig = "", ""
	}
	had := len(x.ends)
	buf := make([]byte, chunk)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.ReadAt(buf, x.scanned)
		for at := 0; at < n; {
			i := bytes.IndexByte(buf[at:n], '\n')
			if i < 0 {
				break
			}
			at += i + 1
			x.ends = append(x.ends, x.scanned+int64(at))
		}
		x.scanned += int64(n)
		if errors.Is(err, io.EOF) || n == 0 {
			break
		}
		if err != nil {
			return err
		}
	}
	if len(x.ends) > 0 && x.firstSig == "" {
		if x.firstSig, err = signature(f, 0, x.ends[0]); err != nil {
			return err
		}
	}
	if len(x.ends) > had || x.lastSig == "" {
		n := len(x.ends) - 1
		if n >= 0 {
			if x.lastSig, err = signature(f, x.lineStart(n), x.ends[n]); err != nil {
				return err
			}
		}
	}
	return nil
}
