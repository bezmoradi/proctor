package fake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/fakerec"
)

const (
	maxLine     = 1 << 20
	scopeBudget = 256 << 20
)

type location struct {
	given string
	real  string
}

type book struct {
	given  string
	dir    string
	name   string
	real   string
	index  index
	broken map[uint64]string
}

type folder struct {
	location
	books map[string]*book
}

func newBook(path string) *book {
	return &book{given: path, dir: filepath.Dir(path), name: filepath.Base(path), broken: map[uint64]string{}}
}

func (d *Driver) configureFile(raw any) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var c struct {
		Endpoint   *string `json:"endpoint"`
		CABundle   *string `json:"ca_bundle"`
		SimFile    any     `json:"sim_file"`
		File       *string `json:"file"`
		Folder     *string `json:"folder"`
		Repository *struct {
			Root string `json:"root"`
		} `json:"repository"`
	}
	if err := protocol.Decode(raw, &c); err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v (%s)", err, RuleBinding)
	}
	if c.Endpoint != nil || c.CABundle != nil {
		bad("endpoint and ca_bundle name a sim, and mode %s reads a JSONL file: give file, its absolute path, or folder", d.mode)
	}
	if c.SimFile != nil {
		bad("sim_file is set by Proctor only for a sim's settings file; remove it")
	}
	if c.Repository == nil || !clean(c.Repository.Root) {
		bad("repository.root is set by Proctor, as the clean absolute path of the repository; this command gave none")
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), RuleBinding)
	}
	repo := &location{given: c.Repository.Root}
	if real, err := filepath.EvalSymlinks(repo.given); err == nil {
		repo.real = real
	} else {
		bad("repository.root %s can't be read: %v", repo.given, pathProblem(err))
	}
	switch {
	case c.File != nil && c.Folder != nil:
		bad("give file or folder, not both: file is the one JSONL file the fake reads, folder holds the files each read names with with.file")
	case c.File == nil && c.Folder == nil:
		bad("file is required: the absolute path of the JSONL file the %s writes, such as one under the instance's folder that up makes empty; or folder, for files a one-shot job's outputs bring out", d.spec.noun+" writer")
	case c.File != nil && !clean(*c.File):
		bad("file %q must be a clean absolute path, with no .., . or repeated separator", *c.File)
	case c.Folder != nil && !clean(*c.Folder):
		bad("folder %q must be a clean absolute path, with no .., . or repeated separator", *c.Folder)
	}
	if len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), RuleBinding)
	}
	d.repo = repo
	if c.File != nil {
		d.book = newBook(*c.File)
		if err := d.outside(*c.File, "file"); err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v (%s)", err, RuleBinding)
		}
		return nil
	}
	d.folder = &folder{location: location{given: *c.Folder}, books: map[string]*book{}}
	if err := d.outside(*c.Folder, "folder"); err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v (%s)", err, RuleBinding)
	}
	return nil
}

func (d *Driver) outside(given, what string) error {
	pairs := [][2]string{{given, d.repo.given}}
	if d.repo.real != "" {
		pairs = append(pairs, [2]string{resolved(given), d.repo.real})
	}
	for _, p := range pairs {
		if within(p[0], p[1]) {
			return fmt.Errorf("%s %s is inside the repository (%s), where the tested commit could plant a file that already holds the entries a step expects; give a path outside it, such as one under the instance's folder", what, given, p[1])
		}
	}
	return nil
}

func (d *Driver) settled() bool {
	return d.book != nil && d.book.real != "" || d.folder != nil && d.folder.real != ""
}

func (d *Driver) readyFile() (protocol.ReadyResult, error) {
	switch {
	case d.book != nil:
		if err := d.settleBook(); err != nil {
			return protocol.ReadyResult{Detail: err.Error(), Lasting: true}, nil
		}
		return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("mode %s reads %s, outside the repository", d.mode, d.book.real)}, nil
	case d.folder != nil:
		if err := d.settleFolder(); err != nil {
			return protocol.ReadyResult{Detail: err.Error(), Lasting: true}, nil
		}
		return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("mode %s reads the files each step names under %s, outside the repository", d.mode, d.folder.real)}, nil
	}
	return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver has no connection")
}

func (d *Driver) settleBook() error {
	b := d.book
	if b.real != "" {
		return nil
	}
	if err := d.outside(b.given, "file"); err != nil {
		return fmt.Errorf("%v (%s)", err, RuleBinding)
	}
	dir, err := filepath.EvalSymlinks(b.dir)
	if err != nil {
		return fmt.Errorf("the file's folder %s can't be read: %s; make it, and the file in it, before the run starts, such as with : > \"$file\" in up (%s)", b.dir, pathProblem(err), RuleBinding)
	}
	full := filepath.Join(dir, b.name)
	fi, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the file %s doesn't exist; make it empty before anything writes to it, such as with : > \"$file\" in up, so a wrong path can't read as a file with no entries (%s)", b.given, RuleBinding)
	case err != nil:
		return fmt.Errorf("the file %s can't be read: %s (%s)", b.given, pathProblem(err), RuleFile)
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("the file %s is a symbolic link, and the driver never follows one; give the path of the file itself (%s)", b.given, RuleFile)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("the file %s isn't a regular file; give the path of a file the writer appends to (%s)", b.given, RuleFile)
	}
	if n, ok := links(fi); ok && n != 1 {
		return fmt.Errorf("the file %s has %d hard links, so it may share its content with a file elsewhere; give the writer a file of its own (%s)", b.given, n, RuleFile)
	}
	b.dir = dir
	b.real = full
	return nil
}

func (d *Driver) settleFolder() error {
	f := d.folder
	if f.real != "" {
		return nil
	}
	if err := d.outside(f.given, "folder"); err != nil {
		return fmt.Errorf("%v (%s)", err, RuleBinding)
	}
	real, err := filepath.EvalSymlinks(f.given)
	if err != nil {
		return fmt.Errorf("the folder %s can't be read: %s; make it before the run starts, such as with mkdir in up (%s)", f.given, pathProblem(err), RuleBinding)
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return fmt.Errorf("the folder %s isn't a folder (%s)", f.given, RuleBinding)
	}
	if d.repo.real != "" && within(real, d.repo.real) {
		return fmt.Errorf("the folder %s is inside the repository (%s); give a path outside it (%s)", f.given, d.repo.real, RuleBinding)
	}
	f.real = real
	return nil
}

func (d *Driver) rootedProof() protocol.Proof {
	what := "its file"
	switch {
	case d.folder != nil:
		what = "files under the folder " + d.folder.real
	case d.book != nil:
		what = "the file " + d.book.real
	}
	return protocol.Proof{
		Name:   "rooted_reads",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver only reads, and only %s, outside the repository: every read walks from the file system's root to the file's folder one name at a time, refuses every symbolic link on the way and at the file, and reads only a regular file with one link (%s)", what, RuleFile),
	}
}

func (d *Driver) fileFor(a receivedArgs) (*book, error) {
	if d.book != nil {
		if a.File != nil {
			return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "received: with.file names a file under the binding's folder, and this binding gives file %s; leave with.file out, or bind folder instead (%s)", d.book.given, RuleBinding)
		}
		if d.book.real == "" {
			return nil, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver isn't ready")
		}
		return d.book, nil
	}
	if d.folder == nil || d.folder.real == "" {
		return nil, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver isn't ready")
	}
	if a.File == nil {
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "received: the binding gives folder %s, so with.file must name the file to read under it, such as \"${out}/tmp/spy/records.jsonl\" (%s)", d.folder.given, RuleBinding)
	}
	rel := *a.File
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsFunc(rel, unicode.IsControl) {
		return nil, protocol.Lastingf(protocol.CauseInvalidRequest, "received: with.file %q must be a clean relative path under the binding's folder, without .., . or a leading / (%s)", rel, RuleBinding)
	}
	if b, has := d.folder.books[rel]; has {
		return b, nil
	}
	b := newBook(filepath.Join(d.folder.real, rel))
	b.real = b.given
	d.folder.books[rel] = b
	return b, nil
}

func (d *Driver) receivedFile(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Handle != "" || p.Open {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fake.received takes no handle")
	}
	sc, a, err := d.scope(p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	b, err := d.fileFor(a)
	if err != nil {
		return protocol.CallResult{}, err
	}
	ans, err := d.readBook(ctx, b, sc)
	if err != nil {
		var se *stepError
		switch {
		case errors.As(err, &se):
			return protocol.CallResult{}, protocol.Errorf(se.cause, "%s", se.msg)
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "fake.received of %s stopped at the step's deadline; read less at once with after, or give the step a longer timeout", b.real)
		}
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "fake.received of %s: %v", b.real, err)
	}
	return protocol.CallResult{
		Fact: ans.Fact(),
		Evidence: protocol.Evidence{
			Summary:        d.summary(sc, ans),
			RequestExcerpt: fmt.Sprintf("fake.received of %s, %s", b.real, sc.Describe()),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func (d *Driver) readBook(ctx context.Context, b *book, sc fakerec.Scope) (fakerec.Answer, error) {
	f, err := b.open()
	if err != nil {
		return fakerec.Answer{}, err
	}
	defer func() { _ = f.Close() }()
	x := &b.index
	if err := x.update(ctx, f); err != nil {
		return fakerec.Answer{}, err
	}
	last := x.last()
	bld := fakerec.NewBuilder(sc)
	after := sc.After
	for _, r := range x.resets {
		if after <= r.after {
			bld.Reason("the file was %s after seq %d, the last line the driver had read, so what it held after that read is lost; whatever writes it must only append to it during a run", r.why, r.after)
		}
	}
	if after > last {
		bld.Reason("after is %d, past the file's last line (last_seq %d): it was truncated or replaced since the mark was taken", after, last)
	}
	from := 0
	if after > x.base {
		from = int(min(after-x.base, uint64(len(x.ends))))
	}
	var scope int64
	var large, skipped []string
	kind := d.spec.kinds[0]
	for i := from; i < len(x.ends); i++ {
		if err := ctx.Err(); err != nil {
			return fakerec.Answer{}, err
		}
		seq := x.base + uint64(i) + 1
		start, end := x.lineStart(i), x.ends[i]
		size := end - start
		scope += size
		if scope > scopeBudget {
			bld.Reason("more than %d MiB of lines are in scope", scopeBudget>>20)
			break
		}
		if size > maxLine {
			large = append(large, fmt.Sprintf("line %d is %d bytes", seq, size))
			if err := bld.Add(seq, map[string]any{fakerec.FieldKind: kind, fakerec.FieldTrunc: true}); err != nil {
				return fakerec.Answer{}, err
			}
			continue
		}
		buf := make([]byte, size)
		if _, err := f.ReadAt(buf, start); err != nil {
			return fakerec.Answer{}, failf(protocol.CauseQueryError, "the file %s: reading line %d: %s (%s)", b.real, seq, pathProblem(err), RuleFile)
		}
		buf = bytes.TrimSuffix(bytes.TrimSuffix(buf, []byte("\n")), []byte("\r"))
		if blank(buf) {
			continue
		}
		rec, err := d.parseLine(buf)
		if err != nil {
			if _, told := b.broken[seq]; !told {
				b.broken[seq] = err.Error()
				return fakerec.Answer{}, failf(protocol.CauseUnreadableResponse, "the file %s: line %d %v; each line must be one JSON object of a mode %s entry, so what writes it needs fixing (%s)", b.real, seq, err, d.mode, RuleLine)
			}
			skipped = append(skipped, fmt.Sprintf("line %d %s", seq, err))
			continue
		}
		d.hide(rec)
		if err := bld.Add(seq, rec); err != nil {
			return fakerec.Answer{}, err
		}
	}
	if len(large) > 0 {
		bld.Reason("%s, over the %d MiB a line may hold, so it wasn't read or searched for secrets", firstOf(large), maxLine>>20)
	}
	if len(skipped) > 0 {
		bld.Reason("%s, so it wasn't read; an earlier step was ERROR %s for it", firstOf(skipped), RuleLine)
	}
	return bld.Finish(last, x.scanned-x.lineEnd()), nil
}

func firstOf(list []string) string {
	if len(list) == 1 {
		return list[0]
	}
	return fmt.Sprintf("%s (and %d more lines like it)", list[0], len(list)-1)
}

func resolved(given string) string {
	rest := ""
	for p := given; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return given
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func within(p, dir string) bool {
	if p == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(p, dir)
}

func clean(p string) bool {
	return p != "" && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.ContainsFunc(p, unicode.IsControl)
}

func pathProblem(err error) string {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it doesn't exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.As(err, &pe):
		return pe.Err.Error()
	}
	return err.Error()
}
