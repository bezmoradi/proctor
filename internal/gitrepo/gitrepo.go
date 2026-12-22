package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"

	"proctor/internal/toolpath"
)

type Repo struct {
	dir   string
	mu    sync.Mutex
	blobs *blobReader
}

type Entry struct {
	Mode string
	Type string
	OID  string
	Path string
}

func (e Entry) Regular() bool {
	return e.Type == "blob" && (e.Mode == "100644" || e.Mode == "100755")
}

var oidPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

type NotRepositoryError struct {
	Dir   string
	Given string
}

func (e *NotRepositoryError) Error() string {
	return e.Given + " isn't in a Git repository"
}

type NoFolderError struct {
	Problem string
}

func (e *NoFolderError) Error() string {
	return e.Problem
}

type MissingCommitError struct {
	Rev string
	Why string
}

func (e *MissingCommitError) Error() string {
	return fmt.Sprintf("commit %q isn't in this repository%s", e.Rev, e.Why)
}

type gitError struct {
	cmd  string
	msg  string
	code int
}

func (e *gitError) Error() string { return "git " + e.cmd + ": " + e.msg }

func Open(dir string) (*Repo, error) {
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, &NoFolderError{Problem: "folder " + dir + " doesn't exist"}
	case err != nil:
		return nil, err
	case !fi.IsDir():
		return nil, &NoFolderError{Problem: dir + " isn't a folder"}
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(real)
	if err != nil {
		return nil, err
	}
	if top, ok := topLevels.Load(abs); ok {
		return &Repo{dir: top.(string)}, nil
	}
	r := &Repo{dir: abs}
	out, err := r.git(nil, "rev-parse", "--show-toplevel")
	if err != nil {
		if _, found := NearestGitHolder(abs); !found && foundNoRepository(err) {
			return nil, &NotRepositoryError{Dir: abs, Given: givenAbs(dir)}
		}
		return nil, err
	}
	r.dir = strings.TrimSuffix(string(out), "\n")
	topLevels.Store(abs, r.dir)
	return r, nil
}

var topLevels sync.Map

func foundNoRepository(err error) bool {
	ge, ok := errors.AsType[*gitError](err)
	return ok && strings.HasPrefix(ge.msg, "fatal: not a git repository")
}

func givenAbs(dir string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	wd, err := os.Getwd()
	if err != nil {
		return dir
	}
	return wd + string(filepath.Separator) + dir
}

func NearestGitHolder(real string) (string, bool) {
	for d := real; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return d, true
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}

func (r *Repo) Dir() string { return r.dir }

func (r *Repo) ResolveCommit(rev string) (string, error) {
	if rev == "" {
		return "", fmt.Errorf("empty commit reference")
	}
	out, err := r.git(nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if ge, ok := errors.AsType[*gitError](err); ok && ge.code == 1 {
		return "", r.missingCommit(rev)
	}
	if err != nil {
		return "", fmt.Errorf("commit %q: %w", rev, err)
	}
	oid := strings.TrimSpace(string(out))
	if !oidPattern.MatchString(oid) {
		return "", fmt.Errorf("commit %q resolved to unexpected value %q", rev, oid)
	}
	if _, err := r.git(nil, "cat-file", "-e", oid+"^{tree}"); err != nil {
		return "", fmt.Errorf("tree of commit %s is not available: %w", oid, err)
	}
	return oid, nil
}

func (r *Repo) missingCommit(rev string) error {
	listed, err := r.git(nil, "rev-list", "--all", "--max-count=1")
	if err != nil {
		return fmt.Errorf("commit %q isn't in this repository, and listing its commits failed: %w", rev, err)
	}
	if len(bytes.TrimSpace(listed)) == 0 {
		return &MissingCommitError{Rev: rev, Why: ", which has no commit yet; commit first"}
	}
	shallow, err := r.git(nil, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return fmt.Errorf("commit %q isn't in this repository, and asking whether it is a shallow clone failed: %w", rev, err)
	}
	if strings.TrimSpace(string(shallow)) == "true" {
		return &MissingCommitError{Rev: rev, Why: ", a shallow clone; fetch it, or check out with fetch-depth: 0"}
	}
	return &MissingCommitError{Rev: rev, Why: "; check the name, or fetch the commit"}
}

func (r *Repo) Parents(commit string) ([]string, error) {
	out, err := r.git(nil, "cat-file", "commit", commit)
	if err != nil {
		return nil, err
	}
	var parents []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if line == "" {
			break
		}
		if p, ok := strings.CutPrefix(line, "parent "); ok {
			parents = append(parents, p)
		}
	}
	return parents, nil
}

func (r *Repo) MergeBases(a, b string) ([]string, error) {
	if !oidPattern.MatchString(a) || !oidPattern.MatchString(b) {
		return nil, fmt.Errorf("merge base of %q and %q: both must be full commit IDs", a, b)
	}
	git, err := toolpath.Look("git")
	if err != nil {
		return nil, fmt.Errorf("git merge-base: %w", err)
	}
	cmd := exec.Command(git, "-C", r.dir, "merge-base", "--all", "--end-of-options", a, b)
	cmd.Env = cleanEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, fmt.Errorf("git merge-base: %s", msg)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && stdout.Len() == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("git merge-base: %v", err)
	}
	bases := strings.Fields(stdout.String())
	for _, o := range bases {
		if !oidPattern.MatchString(o) {
			return nil, fmt.Errorf("git merge-base printed unexpected value %q", o)
		}
	}
	return bases, nil
}

func (r *Repo) Tree(commit string) (map[string]Entry, error) {
	out, err := r.git(nil, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	entries := make(map[string]Entry)
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, path, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			return nil, fmt.Errorf("unexpected ls-tree record %q", rec)
		}
		f := strings.Fields(string(meta))
		if len(f) != 3 {
			return nil, fmt.Errorf("unexpected ls-tree record %q", rec)
		}
		e := Entry{Mode: f[0], Type: f[1], OID: f[2], Path: string(path)}
		entries[e.Path] = e
	}
	return entries, nil
}

func (r *Repo) Index() ([]Entry, error) {
	out, err := r.git(nil, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, ok := bytes.Cut(rec, []byte{'\t'})
		f := strings.Fields(string(meta))
		if !ok || len(f) != 3 {
			return nil, fmt.Errorf("unexpected ls-files record %q", rec)
		}
		typ := "blob"
		if f[0] == "160000" {
			typ = "commit"
		}
		entries = append(entries, Entry{Mode: f[0], Type: typ, OID: f[1], Path: string(p)})
	}
	return entries, nil
}

func (r *Repo) Blob(oid string) ([]byte, error) {
	if !oidPattern.MatchString(oid) {
		return nil, fmt.Errorf("invalid blob id %q", oid)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blobs == nil {
		b, err := startBlobReader(r.dir)
		if err != nil {
			return nil, err
		}
		r.blobs = b
	}
	return r.blobs.read(oid)
}

func (r *Repo) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blobs == nil {
		return nil
	}
	err := r.blobs.close()
	r.blobs = nil
	return err
}

func (r *Repo) Attributes(commit string, paths []string) (map[string]map[string]string, error) {
	result := make(map[string]map[string]string, len(paths))
	if len(paths) == 0 {
		return result, nil
	}
	sorted := append([]string(nil), paths...)
	sort.Strings(sorted)
	var in bytes.Buffer
	for _, p := range sorted {
		in.WriteString(p)
		in.WriteByte(0)
	}
	args := []string{"check-attr", "-a", "-z", "--stdin"}
	if commit != "" {
		args = append(args, "--source="+commit)
	}
	out, err := r.git(&in, args...)
	if err != nil {
		return nil, err
	}
	fields := bytes.Split(out, []byte{0})
	for i := 0; i+2 < len(fields); i += 3 {
		path, attr, value := string(fields[i]), string(fields[i+1]), string(fields[i+2])
		if result[path] == nil {
			result[path] = make(map[string]string)
		}
		result[path][attr] = value
	}
	return result, nil
}

func (r *Repo) git(stdin *bytes.Buffer, args ...string) ([]byte, error) {
	git, err := toolpath.Look("git")
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	full := append([]string{"-C", r.dir, "-c", "core.quotePath=false", "-c", "advice.sparseIndexExpanded=false"}, args...)
	cmd := exec.Command(git, full...)
	cmd.Env = cleanEnv()
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		code := -1
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exit.ExitCode()
		}
		return nil, &gitError{cmd: args[0], msg: msg, code: code}
	}
	if msg != "" {
		return nil, fmt.Errorf("git %s wrote to stderr: %s", args[0], msg)
	}
	return stdout.Bytes(), nil
}

func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_DISCOVERY_ACROSS_FILESYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
	)
}

func (r *Repo) Dirty() (bool, error) {
	out, err := r.git(nil, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

func (r *Repo) WorkingPaths() ([]string, error) {
	out, err := r.git(nil, "ls-files", "-z", "-c", "-o", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var paths []string
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		p := string(rec)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

func GitDirAt(dir string) (string, bool, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false, err
	}
	out, err := (&Repo{dir: real}).git(nil, "rev-parse", "--absolute-git-dir")
	switch {
	case foundNoRepository(err):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	gitDir, err := os.Stat(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return "", false, err
	}
	for d := real; ; d = filepath.Dir(d) {
		fi, err := os.Stat(d)
		switch {
		case err != nil:
			return "", false, err
		case os.SameFile(fi, gitDir):
			return d, true, nil
		case filepath.Dir(d) == d:
			return "", false, nil
		}
	}
}
