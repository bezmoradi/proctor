package integrity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"proctor/internal/gitrepo"
)

func (r *Report) CheckWorkTree(repo *gitrepo.Repo) {
	if r.ProtectedRoot == "" {
		return
	}
	dir := repo.Dir()
	paths, err := repo.WorkingPaths()
	if err != nil {
		r.CheckUnlisted(nil, err)
		return
	}
	index, err := repo.Index()
	if err != nil {
		r.CheckUnlisted(nil, err)
		return
	}
	gitlinks := map[string]bool{}
	for _, e := range index {
		if e.Type == "commit" {
			gitlinks[e.Path] = true
		}
	}
	entries := map[string]gitrepo.Entry{}
	for _, p := range paths {
		nested := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		r.addDiskEntry(entries, dir, p, nested || gitlinks[p])
	}
	r.checkGitmodules(dir, entries)
	r.checkTree(treeView{
		entries: entries,
		read:    diskReader(dir),
		attrs: func(paths []string) (map[string]map[string]string, error) {
			return repo.Attributes("", paths)
		},
	})
}

func (r *Report) CheckFolder(dir string) {
	if r.ProtectedRoot == "" {
		return
	}
	var extra []string
	if r.Config != nil {
		extra = r.Config.ProtectedPaths
	}
	entries := map[string]gitrepo.Entry{}
	for _, d := range protectedDirs(r.ProtectedRoot, extra) {
		r.addDiskEntry(entries, dir, d, false)
	}
	for _, p := range append(append([]string(nil), repoMetaPaths...), CodeownersPaths...) {
		r.addDiskEntry(entries, dir, p, false)
	}
	tops := []string{r.ProtectedRoot, ".github"}
	for _, e := range extra {
		if before, ok := strings.CutSuffix(e, "/"); ok {
			tops = append(tops, before)
		} else {
			if fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(e))); err == nil && fi.IsDir() {
				r.addFolderEntry(e)
			}
			r.addDiskEntry(entries, dir, e, false)
		}
	}
	for _, top := range tops {
		start := filepath.Join(dir, filepath.FromSlash(top))
		if fi, err := os.Lstat(start); err != nil || !fi.IsDir() {
			continue
		}
		err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel != top && hasGitDir(p) {
					entries[rel] = gitrepo.Entry{Mode: "160000", Type: "commit", Path: rel}
					return filepath.SkipDir
				}
				return nil
			}
			r.addDiskEntry(entries, dir, rel, false)
			return nil
		})
		if err != nil {
			r.CheckUnlisted(nil, err)
			return
		}
	}
	r.checkTree(treeView{entries: entries, read: diskReader(dir)})
}

func (r *Report) addDiskEntry(entries map[string]gitrepo.Entry, dir, p string, gitlink bool) {
	full := filepath.Join(dir, filepath.FromSlash(p))
	fi, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
	case err != nil:
		r.add(Violation, "INT-07", p, "cannot read it in the working tree: %v; let the user who runs Proctor read it, then run again", err)
	case fi.Mode()&fs.ModeSymlink != 0:
		entries[p] = gitrepo.Entry{Mode: "120000", Type: "blob", Path: p}
	case fi.Mode().IsRegular():
		mode := "100644"
		if fi.Mode().Perm()&0o111 != 0 {
			mode = "100755"
		}
		entries[p] = gitrepo.Entry{Mode: mode, Type: "blob", Path: p}
	case fi.IsDir():
		if gitlink || hasGitDir(full) {
			entries[p] = gitrepo.Entry{Mode: "160000", Type: "commit", Path: p}
		}
	default:
		entries[p] = gitrepo.Entry{Mode: fi.Mode().String(), Type: "special file", Path: p}
	}
}

func hasGitDir(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func diskReader(dir string) func(string, gitrepo.Entry) ([]byte, error) {
	return func(p string, _ gitrepo.Entry) ([]byte, error) {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			return nil, fmt.Errorf("cannot read it in the working tree: %v; let the user who runs Proctor read it, then run again", err)
		}
		return data, nil
	}
}

func (r *Report) checkGitmodules(dir string, entries map[string]gitrepo.Entry) {
	data, err := os.ReadFile(filepath.Join(dir, ".gitmodules"))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		r.add(Violation, "INT-13", ".gitmodules", "cannot read it, so a submodule it declares where protected inputs live would go unseen: %v; make it a file that the user who runs Proctor can read", err)
		return
	}
	var extra []string
	if r.Config != nil {
		extra = r.Config.ProtectedPaths
	}
	dirs := protectedDirs(r.ProtectedRoot, extra)
	for line := range strings.Lines(string(data)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "path") {
			continue
		}
		p := path.Clean(strings.Trim(strings.TrimSpace(value), `"`))
		if e, seen := entries[p]; seen && e.Type == "commit" {
			continue
		}
		if Protected(p, r.ProtectedRoot, extra) || ProtectedFolder(p, r.ProtectedRoot, extra) || slices.Contains(dirs, p) {
			r.add(Violation, "INT-13", p, ".gitmodules declares a submodule here, where protected inputs live; remove the submodule and its .gitmodules entry, and commit the files themselves")
		}
	}
}
