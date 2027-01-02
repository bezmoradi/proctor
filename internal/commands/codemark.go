package commands

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"proctor/internal/gitrepo"
)

type codeMark struct {
	repo *gitrepo.Repo
	sum  string
	err  error
}

func markCode(repo *gitrepo.Repo) *codeMark {
	sum, err := filesSum(repo)
	return &codeMark{repo: repo, sum: sum, err: err}
}

func (m *codeMark) changed() string {
	sum, err := m.sum, m.err
	if err == nil {
		sum, err = filesSum(m.repo)
	}
	switch {
	case err != nil:
		return "whether the working tree changed since the run began can't be told: " + err.Error()
	case sum != m.sum:
		return "the working tree changed after the run began, and another instance could test other code than the first"
	}
	return ""
}

func filesSum(repo *gitrepo.Repo) (string, error) {
	paths, err := repo.WorkingPaths()
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	for _, p := range paths {
		fi, err := os.Lstat(filepath.Join(repo.Dir(), filepath.FromSlash(p)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(sum, "%q gone\n", p)
		case err != nil:
			return "", err
		default:
			fmt.Fprintf(sum, "%q %s %d %d\n", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}
