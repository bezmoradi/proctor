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
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const (
	ownerExecutable = 0o100
	maxLFSPointer   = 1024
	lfsPointerStart = "version https://git-lfs.github.com/spec/v1\n"

	ignoreFile     = ".gitignore"
	modifiedInTree = " M "
	statusWidth    = 3
	ruleFields     = 4
	noneIgnored    = 1
)

type Difference struct {
	What   string
	Hidden bool
}

func (r *Repo) Compare(commit string) (*Difference, error) {
	shown, err := r.git(nil, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	modified := map[string]bool{}
	for rec := range strings.SplitSeq(strings.TrimSuffix(string(shown), "\x00"), "\x00") {
		if rec == "" {
			break
		}
		path, unstaged := strings.CutPrefix(rec, modifiedInTree)
		if !unstaged {
			return &Difference{What: shownChange(rec)}, nil
		}
		modified[path] = true
	}
	added, err := r.unforgiving(nil, "ls-files", "-z", "--others", "--exclude-per-directory="+ignoreFile)
	if err != nil {
		return nil, err
	}
	if first, _, found := strings.Cut(string(added), "\x00"); found {
		return &Difference{What: first + " isn't in the commit, and no .gitignore file ignores it", Hidden: true}, nil
	}
	tree := map[string]Entry{}
	if commit != "" {
		if tree, err = r.Tree(commit); err != nil {
			return nil, err
		}
	}
	hiding, err := r.addedIgnoreFile(tree)
	if err != nil {
		return nil, err
	}
	if hiding != "" {
		return &Difference{What: hiding + " isn't in the commit, and it can hide other files that aren't; commit it, or have a committed .gitignore file ignore its folder", Hidden: true}, nil
	}
	path, err := r.differsFrom(commit, tree)
	if err != nil || path == "" {
		return nil, err
	}
	return &Difference{What: path + " isn't as the commit has it", Hidden: !modified[path]}, nil
}

func shownChange(rec string) string {
	status, path := rec[:min(len(rec), statusWidth)], rec[min(len(rec), statusWidth):]
	switch {
	case strings.HasPrefix(status, "??"):
		return path + " isn't in the commit, and no .gitignore file ignores it"
	case strings.HasPrefix(status, " "):
		return path + " has a change that isn't committed"
	}
	return path + " has a staged change that isn't committed"
}

func (r *Repo) unforgiving(stdin *bytes.Buffer, args ...string) ([]byte, error) {
	return r.runGit(r.dir, cleanEnv(), []string{"core.ignoreCase=false", "core.excludesFile=" + os.DevNull}, stdin, args...)
}

func (r *Repo) addedIgnoreFile(tree map[string]Entry) (string, error) {
	listed, err := r.unforgiving(nil, "ls-files", "-z", "--others", "--", ":(top,glob,icase)**/"+ignoreFile)
	if err != nil {
		return "", err
	}
	var files []string
	var folders bytes.Buffer
	for file := range strings.SplitSeq(strings.TrimSuffix(string(listed), "\x00"), "\x00") {
		switch folder := path.Dir(file); {
		case !strings.EqualFold(path.Base(file), ignoreFile):
		case folder == ".":
			return file, nil
		default:
			files = append(files, file)
			folders.WriteString(folder + "\x00")
		}
	}
	if len(files) == 0 {
		return "", nil
	}
	rules, err := r.unforgiving(&folders, "check-ignore", "-z", "--stdin", "--no-index", "--verbose", "--non-matching")
	if ge, ok := errors.AsType[*gitError](err); ok && ge.code == noneIgnored {
		return files[0], nil
	}
	if err != nil {
		return "", err
	}
	fields := strings.Split(strings.TrimSuffix(string(rules), "\x00"), "\x00")
	if len(fields) != ruleFields*len(files) {
		return "", fmt.Errorf("git check-ignore printed %d fields for %d folders", len(fields), len(files))
	}
	for i, file := range files {
		source, pattern := fields[ruleFields*i], fields[ruleFields*i+2]
		if _, committed := tree[source]; !committed || strings.HasPrefix(pattern, "!") {
			return file, nil
		}
	}
	return "", nil
}

func (r *Repo) differsFrom(commit string, tree map[string]Entry) (path string, err error) {
	c := &checkout{repo: r, commit: commit}
	defer func() { err = errors.Join(err, c.close()) }()
	type item struct {
		at    int
		entry Entry
	}
	paths := slices.Sorted(maps.Keys(tree))
	items := make(chan item)
	stop := make(chan struct{})
	var mu sync.Mutex
	first := len(paths)
	var failed error
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for it := range items {
				same, err := c.holds(it.entry)
				if err == nil && same {
					continue
				}
				mu.Lock()
				if first == len(paths) {
					close(stop)
				}
				if it.at < first {
					first, failed = it.at, err
				}
				mu.Unlock()
				return
			}
		})
	}
feed:
	for i, p := range paths {
		select {
		case items <- item{at: i, entry: tree[p]}:
		case <-stop:
			break feed
		}
	}
	close(items)
	wg.Wait()
	if failed != nil || first == len(paths) {
		return "", failed
	}
	return paths[first], nil
}

type checkout struct {
	repo   *Repo
	commit string
	mu     sync.Mutex
	made   bool
	bare   string
	env    []string
	err    error

	folders sync.Map
}

func (c *checkout) holds(e Entry) (bool, error) {
	if linked, err := c.throughLink(path.Dir(e.Path)); err != nil || linked {
		return false, err
	}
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
		return holdsSubmodule(c.repo.until, path, fi, e.OID)
	case e.Mode == "120000":
		if fi.Mode()&fs.ModeSymlink == 0 {
			return false, nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		oid, err := BlobID(strings.NewReader(target), int64(len(target)), len(e.OID))
		return oid == e.OID, err
	case e.Regular():
		if !fi.Mode().IsRegular() || (fi.Mode()&ownerExecutable != 0) != (e.Mode == "100755") {
			return false, nil
		}
		return c.holdsFile(path, e)
	}
	return false, fmt.Errorf("%s has the unexpected mode %s in commit %s", e.Path, e.Mode, c.commit)
}

func (c *checkout) throughLink(folder string) (bool, error) {
	if folder == "." {
		return false, nil
	}
	if linked, known := c.folders.Load(folder); known {
		return linked == true, nil
	}
	linked, err := c.throughLink(path.Dir(folder))
	if err != nil {
		return false, err
	}
	if !linked {
		fi, err := os.Lstat(filepath.Join(c.repo.dir, filepath.FromSlash(folder)))
		switch {
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		case err != nil:
			return false, err
		default:
			linked = fi.Mode()&fs.ModeSymlink != 0
		}
	}
	c.folders.Store(folder, linked)
	return linked, nil
}

func holdsSubmodule(until *interrupt, path string, fi fs.FileInfo, oid string) (bool, error) {
	if !fi.IsDir() {
		return false, nil
	}
	if _, err := os.Lstat(filepath.Join(path, ".git")); errors.Is(err, fs.ErrNotExist) {
		inside, err := os.ReadDir(path)
		return len(inside) == 0, err
	} else if err != nil {
		return false, err
	}
	sub := &Repo{dir: path, until: until}
	top, err := sub.git(nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, err
	}
	compared, err := os.Stat(strings.TrimSuffix(string(top), "\n"))
	if err != nil || !os.SameFile(fi, compared) {
		return false, err
	}
	head, err := sub.ResolveCommit("HEAD")
	if err != nil || head != oid {
		return false, err
	}
	differs, err := sub.Compare(head)
	return differs == nil, err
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
	oid, err := BlobID(f, fi.Size(), len(e.OID))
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

func BlobID(content io.Reader, size int64, idLength int) (string, error) {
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
	return c.repo.runGit(c.bare, c.env, []string{"core.attributesFile=" + os.DevNull}, stdin, args...)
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
	if _, err := c.repo.runGit(c.bare, cleanEnv(), nil, nil, "init", "-q", "--bare", "--template=", "--object-format="+strings.TrimSpace(string(format))); err != nil {
		return err
	}
	c.env = append(cleanEnv(), "GIT_DIR="+c.bare, "GIT_OBJECT_DIRECTORY="+strings.TrimSuffix(string(objects), "\n"), "GIT_ATTR_SOURCE="+c.commit, "GIT_ATTR_NOSYSTEM=1")
	return nil
}

func (c *checkout) close() error {
	if c.bare == "" {
		return nil
	}
	if err := os.RemoveAll(c.bare); err != nil {
		return fmt.Errorf("removing the temporary repository: %w", err)
	}
	return nil
}
