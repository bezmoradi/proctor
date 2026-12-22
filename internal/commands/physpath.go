package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

type physicalPath struct {
	existing string
	missing  []string
}

func (p physicalPath) path() string {
	return filepath.Join(append([]string{p.existing}, p.missing...)...)
}

func (ph physicalPath) folder(kind outputKind) string {
	if len(ph.missing) > 0 {
		return ph.existing
	}
	if kind != reportFile {
		if fi, err := os.Stat(ph.existing); err == nil && fi.IsDir() {
			return ph.existing
		}
	}
	return filepath.Dir(ph.existing)
}

func isSeparator(r rune) bool {
	return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r))
}

func shownFolder(given string) string {
	given = strings.TrimRightFunc(given, isSeparator)
	switch i := strings.LastIndexFunc(given, isSeparator); i {
	case -1:
		return "."
	case 0:
		return given[:1]
	default:
		return given[:i]
	}
}

func resolvePhysical(given string) (physicalPath, error) {
	cur := filepath.VolumeName(given)
	rest := given[len(cur):]
	if rest == "" || !os.IsPathSeparator(rest[0]) {
		wd, err := os.Getwd()
		if err != nil {
			return physicalPath{}, fmt.Errorf("the current folder: %w", err)
		}
		if cur, err = filepath.EvalSymlinks(wd); err != nil {
			return physicalPath{}, fmt.Errorf("the current folder: %w", err)
		}
	} else {
		cur += string(filepath.Separator)
	}
	parts := strings.FieldsFunc(rest, isSeparator)
	last := len(parts) - 1
	for last >= 0 && parts[last] == "." {
		last--
	}
	var missing []string
	for i, part := range parts {
		shown := strings.Join(parts[:i+1], "/")
		if filepath.IsAbs(given) {
			shown = "/" + shown
		}
		switch {
		case len(missing) > 0 && (part == "." || part == ".."):
			return physicalPath{}, fmt.Errorf("%s doesn't exist", shownFolder(shown))
		case len(missing) > 0:
			missing = append(missing, part)
		case part == "." || part == "..":
			fi, err := os.Stat(cur)
			switch {
			case err != nil:
				return physicalPath{}, fmt.Errorf("%s: %w", shownFolder(shown), pathCause(err))
			case !fi.IsDir():
				return physicalPath{}, fmt.Errorf("%s isn't a folder", shownFolder(shown))
			case part == "..":
				cur = filepath.Dir(cur)
			}
		default:
			next := filepath.Join(cur, part)
			fi, err := os.Lstat(next)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				missing = []string{part}
			case errors.Is(err, syscall.ENOTDIR):
				return physicalPath{}, fmt.Errorf("%s isn't a folder", shownFolder(shown))
			case err != nil:
				return physicalPath{}, fmt.Errorf("%s: %w", shown, pathCause(err))
			case fi.Mode()&fs.ModeSymlink != 0 && i != last:
				real, err := filepath.EvalSymlinks(next)
				if err != nil {
					return physicalPath{}, fmt.Errorf("%s is a symbolic link Proctor can't follow: %w", shown, pathCause(err))
				}
				cur = real
			default:
				cur = next
			}
		}
	}
	return physicalPath{existing: cur, missing: missing}, nil
}

type missingFolderError struct{ folder string }

func (e *missingFolderError) Error() string {
	return "its folder " + e.folder + " doesn't exist; create it first"
}

func (ph physicalPath) target(given string) (target, parent string, err error) {
	switch len(ph.missing) {
	case 0:
		return ph.existing, filepath.Dir(ph.existing), nil
	case 1:
		fi, err := os.Stat(ph.existing)
		if err != nil {
			return "", "", err
		}
		if !fi.IsDir() {
			return "", "", fmt.Errorf("%s isn't a folder", shownFolder(given))
		}
		return ph.path(), ph.existing, nil
	}
	return "", "", &missingFolderError{shownFolder(given)}
}

func pathCause(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

func realFolder(given string) (string, error) {
	ph, err := resolvePhysical(given)
	if err != nil {
		return "", err
	}
	if len(ph.missing) > 0 {
		return "", fmt.Errorf("%s doesn't exist", given)
	}
	return filepath.EvalSymlinks(ph.existing)
}
