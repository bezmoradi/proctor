package protdiff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"proctor/internal/gitrepo"
)

type Source interface {
	ResolveCommit(rev string) (string, error)
	Tree(commit string) (map[string]gitrepo.Entry, error)
	Blob(oid string) ([]byte, error)
}

type Folders struct {
	files map[string]folderFile
}

type folderFile struct {
	path string
	link bool
}

func NewFolders() *Folders {
	return &Folders{files: map[string]folderFile{}}
}

func (f *Folders) ResolveCommit(dir string) (string, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("folder %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", dir)
	}
	return filepath.ToSlash(filepath.Clean(dir)), nil
}

func (f *Folders) Tree(dir string) (map[string]gitrepo.Entry, error) {
	root := filepath.FromSlash(dir)
	entries := map[string]gitrepo.Entry{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		var mode string
		var data []byte
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			mode, data = "120000", []byte(filepath.ToSlash(target))
		case fi.Mode().IsRegular():
			mode = "100644"
			if fi.Mode().Perm()&0o111 != 0 {
				mode = "100755"
			}
			if data, err = os.ReadFile(p); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s isn't a folder, a regular file or a symbolic link, the only things proctor diff compares; remove it, or compare copies of the folders without it", p)
		}
		oid, err := contentID(data)
		if err != nil {
			return err
		}
		f.files[oid] = folderFile{path: p, link: mode == "120000"}
		entries[filepath.ToSlash(rel)] = gitrepo.Entry{Mode: mode, Type: "blob", OID: oid, Path: filepath.ToSlash(rel)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func (f *Folders) Blob(oid string) ([]byte, error) {
	file, ok := f.files[oid]
	if !ok {
		return nil, fmt.Errorf("no file read from the compared folders has the content %s", oid)
	}
	var data []byte
	if file.link {
		target, err := os.Readlink(file.path)
		if err != nil {
			return nil, err
		}
		data = []byte(filepath.ToSlash(target))
	} else {
		var err error
		if data, err = os.ReadFile(file.path); err != nil {
			return nil, err
		}
	}
	now, err := contentID(data)
	if err != nil {
		return nil, err
	}
	if now != oid {
		return nil, errors.New(file.path + " changed while proctor diff compared the folders")
	}
	return data, nil
}

func contentID(data []byte) (string, error) {
	return gitrepo.BlobID(bytes.NewReader(data), int64(len(data)), hex.EncodedLen(sha256.Size))
}
