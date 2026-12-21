package integrity

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
)

type Source interface {
	ReadFile(p string) (data []byte, ok bool, err error)
}

var CodeownersPaths = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}

var repoMetaPaths = []string{".gitattributes", ".gitmodules", ".lfsconfig"}

func Protected(p, root string, extra []string) bool {
	return protectedBy(strings.Split(p, "/"), root, extra, func(_ int, part, w string) bool { return part == w })
}

func ProtectedParts(parts []string, exact int, root string, extra []string) bool {
	return protectedBy(parts, root, extra, onDiskMatch(exact))
}

func FolderMeetsProtected(parts []string, exact int, root string, extra []string) bool {
	same := onDiskMatch(exact)
	meets := func(entry string) bool {
		if entry == "" {
			return false
		}
		want := strings.Split(strings.TrimSuffix(entry, "/"), "/")
		for i := range min(len(want), len(parts)) {
			if !same(i, parts[i], want[i]) {
				return false
			}
		}
		return true
	}
	return meets(root) || meets(".github") || slices.ContainsFunc(repoMetaPaths, meets) || slices.ContainsFunc(CodeownersPaths, meets) || slices.ContainsFunc(extra, meets)
}

func onDiskMatch(exact int) func(i int, part, w string) bool {
	return func(i int, part, w string) bool {
		return i < exact && part == w || i >= exact && strings.EqualFold(part, w) || mayBeOtherForm(part, w)
	}
}

func mayBeOtherForm(a, b string) bool {
	switch aASCII, bASCII := isASCII(a), isASCII(b); {
	case aASCII && bASCII:
		return false
	case aASCII:
		return asciiInOrder(b, a)
	case bASCII:
		return asciiInOrder(a, b)
	}
	return true
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiInOrder(mixed, ascii string) bool {
	j := 0
	for i := range len(mixed) {
		c := mixed[i]
		if c >= utf8.RuneSelf {
			continue
		}
		for j < len(ascii) && unicode.ToLower(rune(ascii[j])) != unicode.ToLower(rune(c)) {
			j++
		}
		if j == len(ascii) {
			return false
		}
		j++
	}
	return true
}

func protectedBy(parts []string, root string, extra []string, same func(i int, part, w string) bool) bool {
	starts := func(prefix string, longer bool) bool {
		want := strings.Split(prefix, "/")
		if len(parts) < len(want) || longer && len(parts) == len(want) {
			return false
		}
		for i, w := range want {
			if !same(i, parts[i], w) {
				return false
			}
		}
		return true
	}
	is := func(name string) bool {
		return len(parts) == strings.Count(name, "/")+1 && starts(name, false)
	}
	if root != "" && starts(root, true) || starts(".github", true) || slices.ContainsFunc(repoMetaPaths, is) || slices.ContainsFunc(CodeownersPaths, is) {
		return true
	}
	for _, e := range extra {
		if folder, ok := strings.CutSuffix(e, "/"); ok && starts(folder, true) || is(e) {
			return true
		}
	}
	return false
}

func ProtectedFolder(dir, root string, extra []string) bool {
	d := dir + "/"
	if strings.HasPrefix(d, root+"/") {
		return true
	}
	for _, e := range extra {
		if strings.HasSuffix(e, "/") && strings.HasPrefix(d, e) {
			return true
		}
	}
	return false
}

func checkRelPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("path is empty")
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q is absolute", p)
	case strings.ContainsAny(p, "\\\x00"):
		return fmt.Errorf("path %q contains a backslash or NUL", p)
	}
	if slices.Contains(strings.Split(p, "/"), "..") {
		return fmt.Errorf("path %q leaves its folder", p)
	}
	if path.Clean(p) != p || p == "." {
		return fmt.Errorf("path %q is not in clean form (expected %q)", p, path.Clean(p))
	}
	return nil
}

func CheckCommit(repo *gitrepo.Repo, commit, configPath string) *Report {
	src, err := NewCommitSource(repo, commit)
	if err != nil {
		r := &Report{ConfigPath: configPath, Hashes: map[string]string{}}
		r.add(Violation, "INT-08", "", "%v; check that this clone has the commit, and fetch it if not", err)
		return r
	}
	r := Load(src, configPath)
	r.Commit = src.oid
	r.CheckCommitTree(repo, src)
	return r
}

func (r *Report) CheckCommitTree(repo *gitrepo.Repo, src *CommitSource) {
	r.checkTree(treeView{
		entries: src.tree,
		read: func(_ string, e gitrepo.Entry) ([]byte, error) {
			data, err := repo.Blob(e.OID)
			if err != nil {
				return nil, fmt.Errorf("cannot read blob: %v; check that the clone is whole, and fetch the commit again if not", err)
			}
			return data, nil
		},
		attrs: func(paths []string) (map[string]map[string]string, error) {
			return repo.Attributes(src.oid, paths)
		},
	})
}

type treeView struct {
	entries map[string]gitrepo.Entry
	read    func(p string, e gitrepo.Entry) ([]byte, error)
	attrs   func(paths []string) (map[string]map[string]string, error)
}

var lfsPointer = []byte("version https://git-lfs.github.com/spec/")

func (r *Report) checkTree(t treeView) {
	if r.ProtectedRoot == "" {
		return
	}
	var extra []string
	if r.Config != nil {
		extra = r.Config.ProtectedPaths
	}

	for _, e := range extra {
		if strings.HasSuffix(e, "/") {
			continue
		}
		for p := range t.entries {
			if strings.HasPrefix(p, e+"/") {
				r.addFolderEntry(e)
				break
			}
		}
	}

	reported := map[string]bool{}
	for _, d := range protectedDirs(r.ProtectedRoot, extra) {
		if e, ok := t.entries[d]; ok && !reported[d] {
			reported[d] = true
			r.add(Violation, "INT-13", d, "should be a folder holding protected inputs, but is a %s (mode %s); make it a real folder holding the files themselves", kindOf(e), e.Mode)
		}
	}

	var protectedPaths []string
	for _, p := range sortedKeys(t.entries) {
		if Protected(p, r.ProtectedRoot, extra) {
			protectedPaths = append(protectedPaths, p)
		}
	}
	var attrs map[string]map[string]string
	var attrErr error
	if t.attrs != nil {
		attrs, attrErr = t.attrs(protectedPaths)
	}

	var regular, codeowners []string
	for _, p := range protectedPaths {
		e := t.entries[p]
		if !e.Regular() {
			r.add(Violation, "INT-13", p, "protected input is a %s (mode %s); only regular files are allowed, so commit the file itself there", kindOf(e), e.Mode)
			continue
		}
		regular = append(regular, p)
		data, err := t.read(p, e)
		if err != nil {
			r.add(Violation, "INT-07", p, "%v", err)
			continue
		}
		switch {
		case bytes.HasPrefix(data, lfsPointer):
			r.add(Violation, "INT-13", p, "protected input is a Git LFS pointer; commit the file itself, outside Git LFS")
		case attrs[p]["filter"] == "lfs":
			r.add(Violation, "INT-13", p, "protected input is stored in Git LFS (its Git attribute filter is lfs); commit the file itself, outside Git LFS")
		}
		if !Protected(p, r.ProtectedRoot, nil) {
			if r.ProtectedPathHashes == nil {
				r.ProtectedPathHashes = map[string]string{}
			}
			r.ProtectedPathHashes[p] = sha(data)
		}
		if slices.Contains(CodeownersPaths, p) {
			codeowners = append(codeowners, p)
		}
	}
	r.CheckUnlisted(regular, nil)
	if len(codeowners) > 1 {
		r.add(Violation, "INT-11", "", "more than one CODEOWNERS file (%s); keep exactly one", strings.Join(codeowners, ", "))
	}

	if attrErr != nil {
		r.add(Violation, "INT-14", "", "cannot evaluate Git attributes: %v; check that git runs and can read this repository", attrErr)
	}
	for _, p := range protectedPaths {
		for _, a := range sortedKeys(attrs[p]) {
			if forbiddenAttr(a) {
				r.add(Violation, "INT-14", p, "Git attribute %q is %s on a protected path; remove it from the .gitattributes line that matches this path, so its diff shows in review", a, attrs[p][a])
			}
		}
	}
}

func (r *Report) addFolderEntry(e string) {
	r.add(Invalid, "INT-13", e, "protected_paths: %s is a folder, but an entry without a trailing / protects only a file of that name, so nothing in it is protected; write it as %s/", e, e)
}

func protectedDirs(root string, extra []string) []string {
	var dirs []string
	addWithAncestors := func(d string) {
		for ; d != "." && d != "" && d != "/"; d = path.Dir(d) {
			dirs = append(dirs, d)
		}
	}
	addWithAncestors(root)
	addWithAncestors(".github")
	for _, e := range extra {
		if folder, ok := strings.CutSuffix(e, "/"); ok {
			addWithAncestors(folder)
		} else {
			addWithAncestors(path.Dir(e))
		}
	}
	return dirs
}

func forbiddenAttr(a string) bool {
	switch a {
	case "diff", "binary", "text", "eol", "crlf", "filter", "working-tree-encoding", "ident",
		"linguist-generated", "export-ignore", "export-subst":
		return true
	}
	return false
}

func (r *Report) CheckUnlisted(paths []string, err error) {
	if r.ProtectedRoot == "" || r.Manifest == nil || r.manifestPartial {
		return
	}
	if err != nil {
		r.add(Violation, "INT-05", r.ProtectedRoot, "cannot list the files under %s/ to look for specifications the manifest doesn't list: %v; check the folder's permissions, so the user who runs Proctor can read it", r.ProtectedRoot, err)
		return
	}
	for _, p := range paths {
		if !isSpecCandidate(p, r) || r.listed[p] {
			continue
		}
		r.Unlisted = append(r.Unlisted, p)
		r.add(Violation, "INT-05", p, "looks like a specification, but the manifest doesn't list it, so it would never run; list it in the manifest, or move a file that isn't a specification under %s/environments/, or declare it as mutation.mutants, dimensions or discovery in %s", r.ProtectedRoot, r.ConfigPath)
	}
}

func (s *CommitSource) OID() string {
	return s.oid
}

func isSpecCandidate(p string, r *Report) bool {
	if !strings.HasPrefix(p, r.ProtectedRoot+"/") {
		return false
	}
	if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
		return false
	}
	if p == r.ConfigPath || strings.HasPrefix(p, r.ProtectedRoot+"/environments/") {
		return false
	}
	if r.Config != nil && p == r.ProtectedRoot+"/"+r.Config.Manifest {
		return false
	}
	if r.MutantsPath != "" && p == r.MutantsPath {
		return false
	}
	if r.DimensionsPath != "" && p == r.DimensionsPath {
		return false
	}
	if r.DiscoveryPath != "" && p == r.DiscoveryPath {
		return false
	}
	if r.IsApproved(p) {
		return false
	}
	if r.Config != nil {
		for name, d := range r.Config.Drivers {
			if d.Repository() && strings.HasPrefix(p, model.DriverFolder(r.ProtectedRoot, name)+"/") {
				return false
			}
		}
	}
	return true
}

const (
	kindSymlink   = "symbolic link"
	kindFolder    = "folder"
	kindFile      = "file"
	kindDeleted   = "deleted file"
	kindUnderLink = "file under a symbolic link"
)

func kindOf(e gitrepo.Entry) string {
	switch {
	case e.Mode == "120000":
		return kindSymlink
	case e.Type == "commit":
		return "submodule"
	case e.Type == "tree":
		return kindFolder
	case e.Type == "blob":
		return kindFile
	default:
		return e.Type
	}
}

type CommitSource struct {
	repo *gitrepo.Repo
	oid  string
	tree map[string]gitrepo.Entry
}

func NewCommitSource(repo *gitrepo.Repo, commit string) (*CommitSource, error) {
	oid, err := repo.ResolveCommit(commit)
	if err != nil {
		return nil, err
	}
	tree, err := repo.Tree(oid)
	if err != nil {
		return nil, err
	}
	return &CommitSource{repo: repo, oid: oid, tree: tree}, nil
}

func (s *CommitSource) ReadFile(p string) ([]byte, bool, error) {
	e, ok := s.tree[p]
	if !ok {
		return nil, false, nil
	}
	if !e.Regular() {
		return nil, false, fmt.Errorf("%s is a %s, not a regular file", p, kindOf(e))
	}
	data, err := s.repo.Blob(e.OID)
	if err != nil {
		return nil, false, fmt.Errorf("%w; check that the clone is whole, and fetch the commit again if not", err)
	}
	return data, true, nil
}

type WorkTreeSource struct {
	Root string
}

func (s WorkTreeSource) notExecutable(p string) (string, bool) {
	if runtime.GOOS == "windows" {
		return "", false
	}
	fi, err := os.Stat(filepath.Join(s.Root, filepath.FromSlash(p)))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0 {
		return "", false
	}
	return "set its executable bit (chmod +x " + p + ") and commit the change", true
}

func (s *CommitSource) notExecutable(p string) (string, bool) {
	if e, ok := s.tree[p]; !ok || e.Mode != "100644" {
		return "", false
	}
	return "its Git mode in the commit is 100644, not 100755; set its executable bit (chmod +x " + p + ", or git update-index --chmod=+x " + p + ") and commit the change", true
}

func (s WorkTreeSource) ReadFile(p string) ([]byte, bool, error) {
	if err := checkRelPath(p); err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(p)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("%w; check its permissions, so the user who runs Proctor can read it", err)
	}
	return data, true, nil
}
