package protdiff

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"proctor/internal/gitrepo"
)

const WorkingTree = "working tree"

type Worktree struct {
	root  string
	repo  *gitrepo.Repo
	files map[string]gitrepo.WorkingFile
	blobs map[string][]byte
}

func NewWorktree(repo *gitrepo.Repo, configPath string) *Worktree {
	return &Worktree{root: path.Dir(configPath) + "/", repo: repo, files: map[string]gitrepo.WorkingFile{}, blobs: map[string][]byte{}}
}

func (w *Worktree) ResolveCommit(rev string) (string, error) {
	if rev == WorkingTree {
		return WorkingTree, nil
	}
	return w.repo.ResolveCommit(rev)
}

func (w *Worktree) Tree(commit string) (map[string]gitrepo.Entry, error) {
	var entries map[string]gitrepo.Entry
	var err error
	if commit == WorkingTree {
		var files map[string]gitrepo.WorkingFile
		if entries, files, err = w.repo.WorkingTree(); err != nil {
			return nil, err
		}
		for oid, f := range files {
			w.files[oid] = f
		}
	} else if entries, err = w.repo.Tree(commit); err != nil {
		return nil, err
	}
	var fetch []string
	seen := map[string]bool{}
	for p, e := range entries {
		_, local := w.files[e.OID]
		_, cached := w.blobs[e.OID]
		if e.Type == "blob" && strings.HasPrefix(p, w.root) && !local && !cached && !seen[e.OID] {
			seen[e.OID] = true
			fetch = append(fetch, e.OID)
		}
	}
	blobs, err := w.repo.Blobs(fetch)
	if err != nil {
		return nil, err
	}
	for oid, data := range blobs {
		w.blobs[oid] = data
	}
	return entries, nil
}

func (w *Worktree) Blob(oid string) ([]byte, error) {
	if data, ok := w.blobs[oid]; ok {
		return data, nil
	}
	data, err := w.read(oid)
	if err != nil {
		return nil, err
	}
	w.blobs[oid] = data
	return data, nil
}

func (w *Worktree) read(oid string) ([]byte, error) {
	f, ok := w.files[oid]
	switch {
	case !ok:
		return w.repo.Blob(oid)
	case f.Link:
		target, err := os.Readlink(f.Path)
		return []byte(filepath.ToSlash(target)), err
	}
	return os.ReadFile(f.Path)
}
