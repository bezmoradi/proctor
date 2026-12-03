package lifecycle

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
)

const KitDirVar = "PROCTOR_KIT_DIR"

//go:embed kit
var kitFS embed.FS

type KitFile struct {
	Name string
	Data []byte
}

func Kit(version string) []KitFile {
	entries, err := fs.ReadDir(kitFS, "kit")
	if err != nil {
		panic(err)
	}
	var files []KitFile
	for _, e := range entries {
		data, err := fs.ReadFile(kitFS, path.Join("kit", e.Name()))
		if err != nil {
			panic(err)
		}
		files = append(files, KitFile{Name: e.Name(), Data: bytes.ReplaceAll(data, []byte("@VERSION@"), []byte(version))})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files
}

func KitIn(parent, version string) (string, error) {
	h := sha256.New()
	for _, f := range Kit(version) {
		fmt.Fprintf(h, "%s\x00%d\x00", f.Name, len(f.Data))
		h.Write(f.Data)
	}
	dir := filepath.Join(parent, "kit-"+hex.EncodeToString(h.Sum(nil))[:16])
	return dir, WriteKit(dir, version)
}

func WriteKit(dir, version string) error {
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("%s isn't a folder, or is a symbolic link", dir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range Kit(version) {
		dest := filepath.Join(dir, f.Name)
		if fi, err := os.Lstat(dest); err == nil && fi.Mode().IsRegular() {
			if have, err := os.ReadFile(dest); err == nil && bytes.Equal(have, f.Data) {
				continue
			}
		} else if err == nil {
			return fmt.Errorf("%s isn't a regular file", dest)
		}
		if err := writeKitFile(dest, f.Data); err != nil {
			return err
		}
	}
	return nil
}

func writeKitFile(dest string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".kit-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(name, 0o644)); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, dest); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
