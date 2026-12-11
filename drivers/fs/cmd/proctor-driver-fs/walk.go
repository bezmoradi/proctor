package main

import (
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

func openRoot(r *root) (*os.Root, error) {
	vol := filepath.VolumeName(r.real)
	top := vol + string(filepath.Separator)
	dir, err := os.OpenRoot(top)
	if err != nil {
		return nil, failf(protocol.CauseQueryError, "root %s: cannot open %s: %v", r.name, top, pathProblem(err))
	}
	rest := strings.TrimPrefix(r.real[len(vol):], string(filepath.Separator))
	if rest == "" {
		return dir, nil
	}
	at := top
	for name := range strings.SplitSeq(rest, string(filepath.Separator)) {
		at = filepath.Join(at, name)
		sub, _, err := descend(dir, name)
		_ = dir.Close()
		if err != nil {
			where := at
			if at != r.real {
				where = fmt.Sprintf("%s, on the way to %s,", at, r.real)
			}
			return nil, failf(protocol.CauseQueryError, "root %s: %s %v, so the driver reads nothing in it; it opens each root at the real path it had when the driver became ready, without following a link; keep the root's folder where it was, not moved, replaced or linked, while Proctor runs (%s)", r.name, where, problem(err), readRule)
		}
		dir = sub
	}
	return dir, nil
}

func problem(err error) string {
	switch {
	case errors.Is(err, errLink), errors.Is(err, errNotDir), errors.Is(err, errChanged):
		return err.Error()
	}
	return "can't be read: " + pathProblem(err)
}

func descend(dir *os.Root, name string) (*os.Root, fs.FileInfo, error) {
	fi, err := dir.Lstat(name)
	switch {
	case err != nil:
		return nil, nil, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, fi, errLink
	case !fi.IsDir():
		return nil, fi, errNotDir
	}
	sub, err := dir.OpenRoot(name)
	if err != nil {
		return nil, fi, errChanged
	}
	st, err := sub.Stat(".")
	if err != nil || !os.SameFile(fi, st) {
		_ = sub.Close()
		return nil, fi, errChanged
	}
	return sub, fi, nil
}

type located struct {
	dir    *os.Root
	name   string
	info   fs.FileInfo
	exists bool
}

func (l *located) close() {
	if l.dir != nil {
		_ = l.dir.Close()
	}
}

func locate(r *root, rel string) (*located, error) {
	dir, err := openRoot(r)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		fi, err := dir.Stat(".")
		if err != nil {
			_ = dir.Close()
			return nil, failf(protocol.CauseQueryError, "root %s: cannot read %s: %v", r.name, r.real, pathProblem(err))
		}
		return &located{dir: dir, name: ".", info: fi, exists: true}, nil
	}
	parts := strings.Split(rel, "/")
	for i, name := range parts[:len(parts)-1] {
		sub, _, err := descend(dir, name)
		switch {
		case err == nil:
			_ = dir.Close()
			dir = sub
			continue
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotDir):
			return &located{dir: dir, name: parts[len(parts)-1]}, nil
		case errors.Is(err, errLink):
			_ = dir.Close()
			at := strings.Join(parts[:i+1], "/")
			return nil, failf(protocol.CauseUnsupportedResult, "%s/%s is a symbolic link, and the fs driver never follows one, so it can't tell what %s/%s is; read %s/%s itself to check the link (%s)", r.name, at, r.name, rel, r.name, at, readRule)
		default:
			_ = dir.Close()
			return nil, failf(protocol.CauseQueryError, "%s/%s %v (%s)", r.name, strings.Join(parts[:i+1], "/"), problem(err), readRule)
		}
	}
	name := parts[len(parts)-1]
	fi, err := dir.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotDir):
		return &located{dir: dir, name: name}, nil
	case err != nil:
		_ = dir.Close()
		return nil, failf(protocol.CauseQueryError, "%s/%s can't be read: %v", r.name, rel, pathProblem(err))
	}
	return &located{dir: dir, name: name, info: fi, exists: true}, nil
}

func kindOf(fi fs.FileInfo) string {
	switch m := fi.Mode(); {
	case m&fs.ModeSymlink != 0:
		return typeSymlink
	case m.IsDir():
		return typeFolder
	case m.IsRegular():
		return typeFile
	}
	return typeOther
}

func modeText(m fs.FileMode) string {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return fmt.Sprintf("%04o", bits)
}

func describe(dir *os.Root, name string, fi fs.FileInfo) map[string]any {
	out := map[string]any{"type": kindOf(fi)}
	switch kindOf(fi) {
	case typeFile:
		out["size"] = fi.Size()
		out["mode"] = modeText(fi.Mode())
		if n, ok := links(fi); ok {
			out["links"] = n
		}
	case typeFolder:
		out["mode"] = modeText(fi.Mode())
	case typeSymlink:
		if t, err := dir.Readlink(name); err == nil {
			out["target"] = t
		}
	}
	return out
}

type opened struct {
	f    *os.File
	info fs.FileInfo
}

func openFile(dir *os.Root, name string, seen fs.FileInfo) (*opened, error) {
	f, err := dir.OpenFile(name, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(seen, st) {
		_ = f.Close()
		return nil, errChanged
	}
	return &opened{f: f, info: st}, nil
}

type content struct {
	head  []byte
	total int64
	sum   string
}

func readAll(ctx context.Context, f io.Reader, keep int) (content, error) {
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var c content
	for {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			if room := keep + 1 - len(c.head); room > 0 {
				c.head = append(c.head, buf[:min(n, room)]...)
			}
			c.total += int64(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return c, err
		}
	}
	c.sum = hex.EncodeToString(h.Sum(nil))
	return c, nil
}
