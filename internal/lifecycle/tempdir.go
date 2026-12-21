package lifecycle

import (
	"os"
	"path/filepath"
)

func TempFolder() (given, real string, err error) {
	given, err = filepath.Abs(os.TempDir())
	if err != nil {
		return "", "", err
	}
	real, err = filepath.EvalSymlinks(given)
	if err != nil {
		return "", "", err
	}
	return given, real, nil
}

func ShownPath(p string) string {
	given, real, err := TempFolder()
	if err != nil || given == real {
		return p
	}
	rel, err := filepath.Rel(real, p)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return p
	}
	return filepath.Join(given, rel)
}
