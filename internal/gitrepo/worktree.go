package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/bezmoradi/proctor/protocol/plural"
)

type WorkingFile struct {
	path string
	link bool
}

type ChangedError struct {
	Path string
}

func (e *ChangedError) Error() string {
	return e.Path + " changed while Proctor read the working tree; run the command again"
}

func (r *Repo) WorkingTree() (map[string]Entry, map[string]WorkingFile, error) {
	staged, err := r.git(nil, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, nil, err
	}
	entries := map[string]Entry{}
	changed := map[string]bool{}
	for rec := range bytes.SplitSeq(staged, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, ok := bytes.Cut(rec, []byte{'\t'})
		f := strings.Fields(string(meta))
		if !ok || len(f) != 3 {
			return nil, nil, fmt.Errorf("unexpected ls-files record %q", rec)
		}
		typ := "blob"
		if f[0] == "160000" {
			typ = "commit"
		}
		entries[string(p)] = Entry{Mode: f[0], Type: typ, OID: f[1], Path: string(p)}
		if f[2] != "0" {
			changed[string(p)] = true
		}
	}
	for _, args := range [][]string{{"diff-files", "-z", "--name-only"}, {"ls-files", "-z", "--others", "--exclude-standard"}} {
		out, err := r.git(nil, args...)
		if err != nil {
			return nil, nil, err
		}
		for p := range bytes.SplitSeq(out, []byte{0}) {
			if len(p) > 0 && !bytes.HasSuffix(p, []byte{'/'}) {
				changed[string(p)] = true
			}
		}
	}
	paths := make([]string, 0, len(changed))
	for p := range changed {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	files := map[string]WorkingFile{}
	var regular []string
	for _, p := range paths {
		full := filepath.Join(r.dir, filepath.FromSlash(p))
		fi, err := os.Lstat(full)
		switch {
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			delete(entries, p)
		case err != nil:
			return nil, nil, err
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(full)
			if err != nil {
				return nil, nil, err
			}
			oid, err := r.hashObject([]byte(filepath.ToSlash(target)))
			if err != nil {
				return nil, nil, err
			}
			entries[p] = Entry{Mode: "120000", Type: "blob", OID: oid, Path: p}
			files[oid] = WorkingFile{path: p, link: true}
		case fi.Mode().IsRegular():
			mode := "100644"
			if fi.Mode().Perm()&0o111 != 0 {
				mode = "100755"
			}
			entries[p] = Entry{Mode: mode, Type: "blob", Path: p}
			regular = append(regular, p)
		case fi.IsDir() && entries[p].Mode == "160000":
		default:
			delete(entries, p)
		}
	}
	if len(regular) == 0 {
		return entries, files, nil
	}
	var in bytes.Buffer
	for _, p := range regular {
		if strings.ContainsAny(p, "\n\r") {
			return nil, nil, fmt.Errorf("%q has a line break in its name, which proctor diff can't read from the working tree", p)
		}
		in.WriteString(p)
		in.WriteByte('\n')
	}
	out, err := r.git(&in, "hash-object", "--stdin-paths")
	if err != nil {
		return nil, nil, err
	}
	oids := strings.Fields(string(out))
	if len(oids) != len(regular) {
		return nil, nil, fmt.Errorf("git hash-object printed %s for %s", plural.Count(len(oids), "ID"), plural.Count(len(regular), "file"))
	}
	for i, p := range regular {
		if !oidPattern.MatchString(oids[i]) {
			return nil, nil, fmt.Errorf("git hash-object printed unexpected value %q", oids[i])
		}
		e := entries[p]
		e.OID = oids[i]
		entries[p] = e
		files[oids[i]] = WorkingFile{path: p}
	}
	return entries, files, nil
}

func (r *Repo) hashObject(content []byte, as ...string) (string, error) {
	out, err := r.git(bytes.NewBuffer(content), append([]string{"hash-object", "-t", "blob", "--stdin"}, as...)...)
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !oidPattern.MatchString(oid) {
		return "", fmt.Errorf("git hash-object printed unexpected value %q", oid)
	}
	return oid, nil
}

func (r *Repo) ReadWorking(f WorkingFile, oid string) ([]byte, error) {
	content, err := f.read(filepath.Join(r.dir, filepath.FromSlash(f.path)))
	if err != nil {
		return nil, err
	}
	now, err := BlobID(bytes.NewReader(content), int64(len(content)), len(oid))
	if err == nil && now != oid && !f.link {
		now, err = r.hashObject(content, "--path="+f.path)
	}
	switch {
	case err != nil:
		return nil, err
	case now != oid:
		return nil, &ChangedError{Path: f.path}
	}
	return content, nil
}

func (f WorkingFile) read(full string) ([]byte, error) {
	if !f.link {
		return os.ReadFile(full)
	}
	target, err := os.Readlink(full)
	return []byte(filepath.ToSlash(target)), err
}

func (r *Repo) Blobs(oids []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(oids) == 0 {
		return out, nil
	}
	var in bytes.Buffer
	for _, oid := range oids {
		if !oidPattern.MatchString(oid) {
			return nil, fmt.Errorf("invalid blob id %q", oid)
		}
		in.WriteString(oid)
		in.WriteByte('\n')
	}
	data, err := r.git(&in, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for _, oid := range oids {
		header, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			return nil, fmt.Errorf("git cat-file --batch stopped before %s", oid)
		}
		var got, typ string
		var size int
		if n, err := fmt.Sscanf(string(header), "%s %s %d", &got, &typ, &size); n != 3 || err != nil || got != oid || typ != "blob" || size < 0 || size+1 > len(rest) || rest[size] != '\n' {
			return nil, fmt.Errorf("git cat-file --batch printed unexpected record %q for %s", header, oid)
		}
		out[oid] = rest[:size:size]
		data = rest[size+1:]
	}
	return out, nil
}
