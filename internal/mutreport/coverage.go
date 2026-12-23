package mutreport

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
)

type block struct {
	startLine, startCol, endLine, endCol int
	count                                int64
}

type Profile struct {
	blocks    map[string][]block
	unmatched map[string]bool
	entries   int
}

type module struct {
	path, dir string
}

func ReadCoverage(profile, root string, files []string) (*Profile, error) {
	fi, err := os.Stat(profile)
	if err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("--coverage: %s isn't a regular file", profile)
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(profile)
	}
	if err != nil {
		return nil, fmt.Errorf("--coverage: %v", err)
	}
	mods, err := modules(root, files)
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f] = true
	}
	c := &Profile{blocks: map[string][]block{}, unmatched: map[string]bool{}}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), "\r")
		if n == 1 {
			if !strings.HasPrefix(line, "mode: ") {
				return nil, fmt.Errorf("--coverage %s: the first line must be \"mode: set\", \"mode: count\" or \"mode: atomic\"; give a text profile from go tool covdata textfmt or -coverprofile", profile)
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "mode: ") {
			continue
		}
		file, b, err := parseBlock(line)
		if err != nil {
			return nil, fmt.Errorf("--coverage %s: line %d: %v", profile, n, err)
		}
		c.entries++
		rel, ok := mapPath(file, root, mods, listed)
		if !ok {
			c.unmatched[file] = true
			continue
		}
		c.blocks[rel] = append(c.blocks[rel], b)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("--coverage %s: %v", profile, err)
	}
	if c.entries == 0 {
		return nil, fmt.Errorf("--coverage %s has no blocks", profile)
	}
	if len(c.blocks) == 0 {
		return nil, fmt.Errorf("--coverage %s names none of the repository's files (%s, none under the module paths in its go.mod files); was it made from this repository?", profile, plural.Count(c.entries, "block"))
	}
	return c, nil
}

func parseBlock(line string) (string, block, error) {
	var b block
	sp := strings.LastIndexByte(line, ' ')
	if sp < 0 {
		return "", b, fmt.Errorf("expected \"file:start,end statements count\"")
	}
	count, err := strconv.ParseInt(line[sp+1:], 10, 64)
	if err != nil {
		return "", b, fmt.Errorf("bad count %q", line[sp+1:])
	}
	rest := line[:sp]
	sp = strings.LastIndexByte(rest, ' ')
	if sp < 0 {
		return "", b, fmt.Errorf("expected \"file:start,end statements count\"")
	}
	if _, err := strconv.Atoi(rest[sp+1:]); err != nil {
		return "", b, fmt.Errorf("bad statement count %q", rest[sp+1:])
	}
	rest = rest[:sp]
	colon := strings.LastIndexByte(rest, ':')
	if colon < 0 {
		return "", b, fmt.Errorf("expected \"file:start,end\"")
	}
	file, span := rest[:colon], rest[colon+1:]
	start, end, ok := strings.Cut(span, ",")
	if !ok {
		return "", b, fmt.Errorf("bad range %q", span)
	}
	var e1, e2 error
	b.startLine, b.startCol, e1 = lineCol(start)
	b.endLine, b.endCol, e2 = lineCol(end)
	if e1 != nil || e2 != nil {
		return "", b, fmt.Errorf("bad range %q", span)
	}
	b.count = count
	return file, b, nil
}

func lineCol(s string) (int, int, error) {
	l, c, ok := strings.Cut(s, ".")
	if !ok {
		return 0, 0, fmt.Errorf("bad position")
	}
	ln, err := strconv.Atoi(l)
	if err != nil {
		return 0, 0, err
	}
	cn, err := strconv.Atoi(c)
	if err != nil {
		return 0, 0, err
	}
	return ln, cn, nil
}

func modules(root string, files []string) ([]module, error) {
	var mods []module
	for _, f := range files {
		if path.Base(f) != "go.mod" || skippedDir(path.Dir(f)) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		mp := modulePath(data)
		if mp == "" {
			continue
		}
		dir := path.Dir(f)
		if dir == "." {
			dir = ""
		}
		mods = append(mods, module{path: mp, dir: dir})
	}
	sort.Slice(mods, func(i, j int) bool { return len(mods[i].path) > len(mods[j].path) })
	return mods, nil
}

func modulePath(data []byte) string {
	for l := range strings.SplitSeq(string(data), "\n") {
		l = strings.TrimSpace(l)
		if i := strings.Index(l, "//"); i >= 0 {
			l = strings.TrimSpace(l[:i])
		}
		if rest, ok := strings.CutPrefix(l, "module"); ok && (strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t")) {
			rest = strings.TrimSpace(rest)
			if u, err := strconv.Unquote(rest); err == nil {
				return u
			}
			return rest
		}
	}
	return ""
}

func mapPath(file, root string, mods []module, listed map[string]bool) (string, bool) {
	if filepath.IsAbs(file) {
		if rel, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(rel, "..") {
			rel = filepath.ToSlash(rel)
			return rel, listed[rel]
		}
		return "", false
	}
	for _, m := range mods {
		if rest, ok := strings.CutPrefix(file, m.path+"/"); ok {
			rel := rest
			if m.dir != "" {
				rel = m.dir + "/" + rest
			}
			return rel, listed[rel]
		}
	}
	return "", false
}

func (c *Profile) Profiled(file string) bool { return len(c.blocks[file]) > 0 }

func (c *Profile) LineRan(file string, line int) (tracked, ran bool) {
	for _, b := range c.blocks[file] {
		if b.startLine <= line && line <= b.endLine {
			tracked = true
			if b.count > 0 {
				return true, true
			}
		}
	}
	return tracked, false
}

func (c *Profile) Unmatched() int { return len(c.unmatched) }

func skippedDir(dir string) bool {
	if dir == "." || dir == "" {
		return false
	}
	for s := range strings.SplitSeq(dir, "/") {
		if s == "vendor" || s == "testdata" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "_") {
			return true
		}
	}
	return false
}
