package commands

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
	"time"

	"proctor/internal/lifecycle"
)

const programLimit = 256 << 20

type pinnedProgram struct {
	name, sum string
}

type programCache struct {
	who     string
	folders []string
	name    string
	pins    []pinnedProgram
	limit   time.Duration
	waiting string
	remedy  string
	fetch   func(ctx context.Context, dir string) error
}

func (c programCache) place(ctx context.Context, stderr io.Writer) (dest string, replaced error, err error) {
	base, err := os.UserCacheDir()
	if err == nil && !filepath.IsAbs(base) {
		err = fmt.Errorf("%q isn't an absolute path", base)
	}
	if err != nil {
		return "", nil, fmt.Errorf("can't find this user's cache folder (%v); %s", err, c.remedy)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", nil, err
	}
	root := base
	for _, d := range append([]string{"proctor"}, c.folders...) {
		root = filepath.Join(root, d)
		if err := cacheFolder(root); err != nil {
			return "", nil, err
		}
	}
	dest = filepath.Join(root, c.name)
	if cacheProblem(dest, c.pins) == nil {
		return dest, nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	unlock, err := lifecycle.Lock(ctx, dest+".lock", func() {
		fmt.Fprintf(stderr, "%s: %s; waiting for it to end\n", c.who, c.waiting)
	})
	if err != nil {
		return "", nil, fmt.Errorf("locking %s: %v", dest+".lock", err)
	}
	defer unlock()
	problem := cacheProblem(dest, c.pins)
	if problem == nil {
		return dest, nil, nil
	}
	left, err := filepath.Glob(filepath.Join(root, "."+c.name+"-*"))
	if err != nil {
		return "", nil, err
	}
	for _, l := range left {
		c.remove(l, stderr)
	}
	tmp, err := os.MkdirTemp(root, "."+c.name+"-")
	if err != nil {
		return "", nil, err
	}
	defer c.remove(tmp, stderr)
	if err := c.fetch(ctx, tmp); err != nil {
		return "", nil, err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", nil, err
	}
	if _, err := os.Lstat(dest); err == nil {
		replaced = problem
		old := tmp + "-old"
		if err := os.Rename(dest, old); err != nil {
			return "", nil, err
		}
		defer c.remove(old, stderr)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", nil, err
	}
	return dest, replaced, nil
}

func (c programCache) remove(dir string, stderr io.Writer) {
	sayIfLeft(stderr, c.who, dir, os.RemoveAll(dir))
}

func withLeft(err, left error) error {
	switch {
	case left == nil || errors.Is(left, fs.ErrNotExist):
		return err
	case err == nil:
		return left
	}
	return fmt.Errorf("%w; %w", err, left)
}

func sayIfLeft(stderr io.Writer, who, path string, err error) {
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "%s: %s couldn't be removed (%s); remove it by hand\n", who, safe(lifecycle.ShownPath(path)), safe(err.Error()))
	}
}

func cacheProblem(dest string, pins []pinnedProgram) error {
	fi, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if p := foreignEntry(dest, fi, true); p != "" {
		return errors.New(p)
	}
	if fi.Mode().Perm() != 0o755 {
		return fmt.Errorf("%s has mode %04o, not 0755", dest, fi.Mode().Perm())
	}
	for _, p := range pins {
		if err := checkProgram(filepath.Join(dest, p.name), p.sum, true); err != nil {
			return err
		}
	}
	return nil
}

func cacheFolder(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if p := foreignEntry(dir, fi, true); p != "" {
		return errors.New(p)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s can be written by other users (mode %04o)", dir, fi.Mode().Perm())
	}
	return nil
}

func checkProgram(file, sum string, everyone bool) error {
	fi, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file", file)
	}
	if everyone && fi.Mode().Perm() != 0o755 {
		return fmt.Errorf("%s has mode %04o, not 0755", file, fi.Mode().Perm())
	}
	f, err := os.OpenFile(file, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return fmt.Errorf("%s changed while it was read", file)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, programLimit+1)); err != nil {
		return fmt.Errorf("reading %s: %v", file, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s has SHA-256 %s, but this proctor pins %s", file, got, sum)
	}
	return nil
}

func verifiedTemp(dir, sum string, r io.Reader) (file string, err error) {
	tmp, err := os.CreateTemp(dir, ".program-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = withLeft(err, os.Remove(tmp.Name()))
		}
	}()
	h := sha256.New()
	n, werr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, programLimit+1))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		return "", err
	}
	if n > programLimit {
		return "", fmt.Errorf("is larger than %d MiB", programLimit>>20)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return "", fmt.Errorf("has SHA-256 %s, but this proctor pins %s; nothing was written", got, sum)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", err
	}
	return tmp.Name(), nil
}
