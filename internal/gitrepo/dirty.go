package gitrepo

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const (
	ownerExecutable = 0o100
	maxLFSPointer   = 1024
	lfsPointerStart = "version https://git-lfs.github.com/spec/v1\n"
)

func (r *Repo) Dirty(commit string) (bool, error) {
	shown, err := r.git(nil, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil || len(shown) > 0 {
		return len(shown) > 0, err
	}
	untracked, err := runGit(r.dir, cleanEnv(), []string{"core.ignoreCase=false", "core.precomposeUnicode=true"}, nil,
		"ls-files", "-z", "--others", "--exclude-per-directory=.gitignore")
	if err != nil || len(untracked) > 0 {
		return len(untracked) > 0, err
	}
	if commit == "" {
		return false, nil
	}
	return r.differsFrom(commit)
}

func (r *Repo) differsFrom(commit string) (bool, error) {
	tree, err := r.Tree(commit)
	if err != nil {
		return false, err
	}
	c := &checkout{repo: r, commit: commit}
	defer c.close()
	entries := make(chan Entry)
	stop := make(chan struct{})
	var once sync.Once
	var differs bool
	var failed error
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for e := range entries {
				same, err := c.holds(e)
				if err != nil || !same {
					once.Do(func() {
						differs, failed = err == nil, err
						close(stop)
					})
					return
				}
			}
		})
	}
feed:
	for _, e := range tree {
		select {
		case entries <- e:
		case <-stop:
			break feed
		}
	}
	close(entries)
	wg.Wait()
	return differs, failed
}

type checkout struct {
	repo   *Repo
	commit string
	mu     sync.Mutex
	made   bool
	bare   string
	env    []string
	err    error
}

func (c *checkout) holds(e Entry) (bool, error) {
	path := filepath.Join(c.repo.dir, filepath.FromSlash(e.Path))
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return false, nil
	case err != nil:
		return false, err
	}
	switch {
	case e.Type == "commit":
		return holdsSubmodule(path, fi, e.OID)
	case e.Mode == "120000":
		if fi.Mode()&fs.ModeSymlink == 0 {
			return false, nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		oid, err := blobID(strings.NewReader(target), int64(len(target)), len(e.OID))
		return oid == e.OID, err
	case e.Regular():
		if !fi.Mode().IsRegular() || (fi.Mode()&ownerExecutable != 0) != (e.Mode == "100755") {
			return false, nil
		}
		return c.holdsFile(path, e)
	}
	return false, fmt.Errorf("%s has the unexpected mode %s in commit %s", e.Path, e.Mode, c.commit)
}

func holdsSubmodule(path string, fi fs.FileInfo, oid string) (bool, error) {
	if !fi.IsDir() {
		return false, nil
	}
	if _, err := os.Lstat(filepath.Join(path, ".git")); errors.Is(err, fs.ErrNotExist) {
		inside, err := os.ReadDir(path)
		return len(inside) == 0, err
	} else if err != nil {
		return false, err
	}
	sub := &Repo{dir: path}
	head, err := sub.ResolveCommit("HEAD")
	if err != nil || head != oid {
		return false, err
	}
	dirty, err := sub.Dirty(head)
	return !dirty, err
}

func (c *checkout) holdsFile(path string, e Entry) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	oid, err := blobID(f, fi.Size(), len(e.OID))
	if err != nil {
		return false, fmt.Errorf("%s: %w", e.Path, err)
	}
	if oid == e.OID {
		return true, nil
	}
	written, err := c.git(nil, "cat-file", "--filters", "--path="+e.Path, e.OID)
	if err != nil {
		return false, err
	}
	if int64(len(written)) == fi.Size() {
		if same, err := sameBytes(f, written); err != nil || same {
			return same, err
		}
	}
	sum, size, ok := lfsPointer(written)
	if !ok || size != fi.Size() {
		return false, nil
	}
	attr, err := c.git(bytes.NewBufferString(e.Path+"\x00"), "check-attr", "-z", "--stdin", "filter")
	if err != nil || string(attr) != e.Path+"\x00filter\x00lfs\x00" {
		return false, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, size)); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == sum, nil
}

func sameBytes(f io.ReaderAt, want []byte) (bool, error) {
	got, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(want))))
	return bytes.Equal(got, want), err
}

func blobID(content io.Reader, size int64, idLength int) (string, error) {
	var h hash.Hash
	switch idLength {
	case hex.EncodedLen(sha1.Size):
		h = sha1.New()
	case hex.EncodedLen(sha256.Size):
		h = sha256.New()
	default:
		return "", fmt.Errorf("an object ID of %d digits is neither SHA-1 nor SHA-256", idLength)
	}
	fmt.Fprintf(h, "blob %d\x00", size)
	n, err := io.Copy(h, content)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", fmt.Errorf("its size changed from %d to %d bytes while it was read", size, n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func lfsPointer(content []byte) (string, int64, bool) {
	rest, ok := strings.CutPrefix(string(content), lfsPointerStart)
	if !ok || len(content) > maxLFSPointer {
		return "", 0, false
	}
	fields := map[string]string{}
	lines := bufio.NewScanner(strings.NewReader(rest))
	for lines.Scan() {
		key, value, _ := strings.Cut(lines.Text(), " ")
		fields[key] = value
	}
	sum, ok := strings.CutPrefix(fields["oid"], "sha256:")
	size, err := strconv.ParseInt(fields["size"], 10, 64)
	return sum, size, ok && err == nil
}

func (c *checkout) git(stdin *bytes.Buffer, args ...string) ([]byte, error) {
	c.mu.Lock()
	if !c.made {
		c.made = true
		c.err = c.makeBare()
	}
	c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	return runGit(c.bare, c.env, []string{"core.attributesFile=" + os.DevNull}, stdin, args...)
}

func (c *checkout) makeBare() error {
	objects, err := c.repo.git(nil, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	format, err := c.repo.git(nil, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	if c.bare, err = os.MkdirTemp("", "proctor-worktree-"); err != nil {
		return err
	}
	if _, err := runGit(c.bare, cleanEnv(), nil, nil, "init", "-q", "--bare", "--template=", "--object-format="+strings.TrimSpace(string(format))); err != nil {
		return err
	}
	c.env = append(cleanEnv(), "GIT_DIR="+c.bare, "GIT_OBJECT_DIRECTORY="+strings.TrimSuffix(string(objects), "\n"), "GIT_ATTR_SOURCE="+c.commit, "GIT_ATTR_NOSYSTEM=1")
	return nil
}

func (c *checkout) close() {
	if c.bare != "" {
		os.RemoveAll(c.bare)
	}
}
