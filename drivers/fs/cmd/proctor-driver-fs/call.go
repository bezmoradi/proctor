package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonl"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const excerptBytes = 1 << 10

type callArgs struct {
	Root    string   `json:"root"`
	Path    *string  `json:"path"`
	Depth   int      `json:"depth"`
	SHA256  bool     `json:"sha256"`
	Exclude []string `json:"exclude"`
	Format  string   `json:"format"`
	After   *string  `json:"after"`
}

func (d *driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Op != opTree && p.Op != opRead {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "unknown operation %q; the fs driver has %s and %s", p.Op, opTree, opRead)
	}
	if d.repo == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fs driver has no connection")
	}
	if p.Credential != nil || p.Handle != "" || p.Open {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fs.%s takes no credential and no handle", p.Op)
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fs.%s: with: %v", p.Op, err)
	}
	r := d.roots[a.Root]
	switch {
	case r == nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "root %q isn't one the fs driver's policy names; name one of its roots (%s)", a.Root, argsRule)
	case r.real == "":
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "root %s isn't ready", a.Root)
	}
	rel := ""
	if a.Path != nil {
		if err := checkRelative(*a.Path); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "path %q %v (%s)", *a.Path, err, argsRule)
		}
		rel = *a.Path
	}
	var res protocol.CallResult
	var err error
	if p.Op == opTree {
		res, err = d.tree(ctx, r, rel, a)
	} else {
		res, err = d.read(ctx, r, rel, a)
	}
	if err != nil {
		var se *stepError
		switch {
		case errors.As(err, &se):
			return protocol.CallResult{}, protocol.Errorf(se.cause, "%s", se.msg)
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "fs.%s of %s stopped at the step's deadline; read less at once, such as a narrower path, a smaller depth or no sha256, or give the step a longer timeout", p.Op, shown(r, rel))
		}
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "fs.%s of %s: %v", p.Op, shown(r, rel), err)
	}
	res.Evidence.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func shown(r *root, rel string) string {
	if rel == "" {
		return r.name
	}
	return r.name + "/" + rel
}

func base(r *root, rel string) map[string]any {
	return map[string]any{"root": r.name, "path": rel, "exists": false, "overflow": false}
}

func (d *driver) requestExcerpt(op string, r *root, rel string, extra string) string {
	s := fmt.Sprintf("fs.%s %s, in root %s at %s", op, shown(r, rel), r.name, r.real)
	if d.target != nil {
		s += " in " + d.target.describe()
	}
	if extra != "" {
		s += ", " + extra
	}
	return s
}

type walker struct {
	ctx     context.Context
	root    *root
	sha     bool
	limit   int
	exclude map[string]bool
	entries []map[string]any
	size    int
	why     string
	deep    string
	after   *string
	last    string
}

func (d *driver) tree(ctx context.Context, r *root, rel string, a callArgs) (protocol.CallResult, error) {
	fact := base(r, rel)
	var opts []string
	if a.Depth > 0 {
		opts = append(opts, fmt.Sprintf("depth %d", a.Depth))
	}
	if a.SHA256 {
		opts = append(opts, "with sha256")
	}
	if len(a.Exclude) > 0 {
		opts = append(opts, "excluding "+strings.Join(a.Exclude, ", "))
	}
	if a.After != nil {
		opts = append(opts, fmt.Sprintf("after %q", *a.After))
	}
	ev := protocol.Evidence{RequestExcerpt: d.requestExcerpt(opTree, r, rel, strings.Join(opts, ", "))}
	depth := a.Depth
	if depth == 0 {
		depth = maxDepth
	}
	w := &walker{ctx: ctx, root: r, sha: a.SHA256, limit: depth, exclude: map[string]bool{}, after: a.After}
	for _, e := range a.Exclude {
		w.exclude[e] = true
	}
	var desc map[string]any
	var word string
	var walk func() error
	if d.target != nil {
		ce, err := d.locateContainer(ctx, r, rel)
		if err != nil {
			return protocol.CallResult{}, err
		}
		if ce.exists {
			desc, word = ce.describe(), ce.word()
		}
		walk = func() error { return w.containerWalk(ctx, d, r, rel) }
	} else {
		loc, err := locate(r, rel)
		if err != nil {
			return protocol.CallResult{}, err
		}
		defer loc.close()
		if loc.exists {
			desc, word = describe(loc.dir, loc.name, loc.info), kindWord(loc.info)
		}
		walk = func() error {
			dir := loc.dir
			if loc.name != "." {
				sub, err := descend(loc.dir, loc.name)
				if err != nil {
					return failf(protocol.CauseQueryError, "%s %v (%s)", shown(r, rel), problem(err), readRule)
				}
				defer sub.Close()
				dir = sub
			}
			return w.walk(dir, "", 1)
		}
	}
	if desc == nil {
		ev.Summary = fmt.Sprintf("%s doesn't exist", shown(r, rel))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	fact["exists"] = true
	for k, v := range desc {
		if k == "type" || k == "mode" || k == "target" {
			fact[k] = v
		}
	}
	if desc["type"] != typeFolder {
		ev.Summary = fmt.Sprintf("%s is a %s, not a folder, so it lists no entries%s", shown(r, rel), word, linkNote(fact))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	if err := walk(); err != nil {
		return protocol.CallResult{}, err
	}
	if w.deep != "" && a.Depth == 0 {
		w.over(fmt.Sprintf("%s holds folders deeper than %d levels, such as %s, which the driver doesn't list", shown(r, rel), maxDepth, w.deep))
	}
	slices.SortFunc(w.entries, func(x, y map[string]any) int { return strings.Compare(x["path"].(string), y["path"].(string)) })
	list := make([]any, len(w.entries))
	for i, e := range w.entries {
		list[i] = e
	}
	fact["entries"] = list
	fact["count"] = len(list)
	fact["last_path"] = w.last
	if w.why != "" {
		fact["overflow"] = true
		fact["overflow_reason"] = w.why
	}
	ev.Summary = fmt.Sprintf("%s lists %d %s", shown(r, rel), len(list), plural.Word(len(list), "entry", "entries"))
	if w.why != "" {
		ev.Summary += "; " + w.why
	}
	ev.ResponseExcerpt = treeExcerpt(w.entries)
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func (w *walker) over(why string) {
	if w.why == "" {
		w.why = why
	}
}

func (w *walker) walk(dir *os.Root, prefix string, level int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	f, err := dir.Open(".")
	if err != nil {
		return failf(protocol.CauseQueryError, "cannot list %s: %v", shown(w.root, strings.TrimSuffix(prefix, "/")), pathProblem(err))
	}
	ents, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return failf(protocol.CauseQueryError, "cannot list %s: %v", shown(w.root, strings.TrimSuffix(prefix, "/")), pathProblem(err))
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	for _, name := range names {
		if w.why != "" {
			return nil
		}
		if w.exclude[name] {
			continue
		}
		p := prefix + name
		fi, err := dir.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return failf(protocol.CauseQueryError, "cannot read %s: %v", shown(w.root, p), pathProblem(err))
		}
		if p > w.last {
			w.last = p
		}
		kept := w.after == nil || p > *w.after
		if kept && len(w.entries) >= maxEntries {
			w.over(fmt.Sprintf("more than %d entries; narrow path, lower depth or exclude folders such as .git", maxEntries))
			return nil
		}
		e := describe(dir, name, fi)
		e["path"] = p
		if !kept {
			if e["type"] == typeFolder && level < w.limit {
				if err := w.walkInto(dir, name, p, level); err != nil {
					return err
				}
			}
			continue
		}
		if w.size += entrySize(e); w.size > answerBudget {
			w.over(fmt.Sprintf("the entries listed before %s fill the driver's %d MiB answer; narrow path, lower depth or exclude folders", p, answerBudget>>20))
			return nil
		}
		if w.sha && e["type"] == typeFile && single(e) {
			sum, err := hashFile(w.ctx, dir, name, fi)
			if err != nil {
				return w.fileErr(p, err)
			}
			e["sha256"] = sum
		}
		w.entries = append(w.entries, e)
		if e["type"] != typeFolder {
			continue
		}
		if level >= w.limit {
			if w.deep == "" && hasEntries(dir, name) {
				w.deep = p
			}
			continue
		}
		if err := w.walkInto(dir, name, p, level); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) walkInto(dir *os.Root, name, p string, level int) error {
	sub, err := descend(dir, name)
	if err != nil {
		return failf(protocol.CauseQueryError, "%s %v (%s)", shown(w.root, p), problem(err), readRule)
	}
	err = w.walk(sub, p+"/", level+1)
	_ = sub.Close()
	return err
}

func single(e map[string]any) bool {
	n, has := e["links"].(int64)
	return !has || n == 1
}

func hasEntries(dir *os.Root, name string) bool {
	sub, err := descend(dir, name)
	if err != nil {
		return false
	}
	defer sub.Close()
	f, err := sub.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) > 0
}

func (w *walker) fileErr(p string, err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, errChanged):
		return failf(protocol.CauseQueryError, "%s changed while the driver opened it; read it again, such as with eventually, once the program has finished writing it (%s)", shown(w.root, p), readRule)
	}
	return failf(protocol.CauseQueryError, "cannot read %s: %v", shown(w.root, p), pathProblem(err))
}

func hashFile(ctx context.Context, dir *os.Root, name string, fi fs.FileInfo) (string, error) {
	o, err := openFile(dir, name, fi)
	if err != nil {
		return "", err
	}
	defer o.f.Close()
	c, err := readAll(ctx, o.f, 0)
	return c.sum, err
}

func entrySize(e map[string]any) int {
	n := 120
	for _, k := range []string{"path", "target"} {
		if s, ok := e[k].(string); ok {
			n += jsonLen(s)
		}
	}
	return n
}

func jsonLen(s string) int {
	n := 2
	for _, r := range s {
		switch {
		case r == utf8.RuneError:
			n += 6
		case r == '"', r == '\\', r == '\n', r == '\r', r == '\t':
			n += 2
		case r < 0x20, r == '<', r == '>', r == '&', r == ' ', r == ' ':
			n += 6
		default:
			n += utf8.RuneLen(r)
		}
	}
	return n
}

func treeExcerpt(entries []map[string]any) string {
	var b strings.Builder
	for i, e := range entries {
		line := fmt.Sprintf("%s %s", e["type"], e["path"])
		if t, ok := e["target"].(string); ok {
			line += " -> " + t
		}
		if s, ok := e["size"].(int64); ok {
			line += fmt.Sprintf(" (%s)", plural.Count(int(s), "byte"))
		}
		if b.Len()+len(line) > excerptBytes {
			fmt.Fprintf(&b, "… and %d more", len(entries)-i)
			break
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func kindWord(fi fs.FileInfo) string {
	switch kindOf(fi) {
	case typeFile:
		return "file"
	case typeSymlink:
		return "symbolic link"
	case typeFolder:
		return "folder"
	}
	return "special file (such as a pipe or socket)"
}

func linkNote(fact map[string]any) string {
	if t, ok := fact["target"].(string); ok {
		return fmt.Sprintf(" (it points to %q, which the fs driver never follows)", t)
	}
	return ""
}

func (d *driver) read(ctx context.Context, r *root, rel string, a callArgs) (protocol.CallResult, error) {
	format := a.Format
	if format == "" {
		format = formatText
	}
	fact := base(r, rel)
	fact["format"] = format
	ev := protocol.Evidence{RequestExcerpt: d.requestExcerpt(opRead, r, rel, "as "+format)}
	var c content
	if d.target != nil {
		ce, err := d.locateContainer(ctx, r, rel)
		if err != nil {
			return protocol.CallResult{}, err
		}
		if !ce.exists {
			ev.Summary = fmt.Sprintf("%s doesn't exist", shown(r, rel))
			return protocol.CallResult{Fact: fact, Evidence: ev}, nil
		}
		fact["exists"] = true
		maps.Copy(fact, ce.describe())
		if ce.kind() != typeFile {
			ev.Summary = fmt.Sprintf("%s is a %s, so the driver read no content%s", shown(r, rel), ce.word(), linkNote(fact))
			return protocol.CallResult{Fact: fact, Evidence: ev}, nil
		}
		if c, err = d.containerContent(ctx, r, rel, ce); err != nil {
			return protocol.CallResult{}, err
		}
	} else {
		loc, err := locate(r, rel)
		if err != nil {
			return protocol.CallResult{}, err
		}
		defer loc.close()
		if !loc.exists {
			ev.Summary = fmt.Sprintf("%s doesn't exist", shown(r, rel))
			return protocol.CallResult{Fact: fact, Evidence: ev}, nil
		}
		fact["exists"] = true
		maps.Copy(fact, describe(loc.dir, loc.name, loc.info))
		if kindOf(loc.info) != typeFile {
			ev.Summary = fmt.Sprintf("%s is a %s, so the driver read no content%s", shown(r, rel), kindWord(loc.info), linkNote(fact))
			return protocol.CallResult{Fact: fact, Evidence: ev}, nil
		}
		o, err := openFile(loc.dir, loc.name, loc.info)
		if err != nil {
			if errors.Is(err, errChanged) {
				return protocol.CallResult{}, failf(protocol.CauseQueryError, "%s changed while the driver opened it; read it again, such as with eventually, once the program has finished writing it (%s)", shown(r, rel), readRule)
			}
			return protocol.CallResult{}, failf(protocol.CauseQueryError, "cannot read %s: %v", shown(r, rel), pathProblem(err))
		}
		defer o.f.Close()
		if n, ok := links(o.info); ok && n != 1 {
			return protocol.CallResult{}, failf(protocol.CauseUnsupportedResult, "%s has %d hard links, so its content may be another file's, outside the root; the fs driver reads only files with one link; have the program write a file of its own there, not a hard link (%s)", shown(r, rel), n, readRule)
		}
		if c, err = readAll(ctx, o.f, keepBytes); err != nil {
			return protocol.CallResult{}, err
		}
	}
	fact["size"] = c.total
	fact["sha256"] = c.sum
	cut := c.total > keepBytes
	head := c.head
	if cut {
		head = head[:keepBytes]
	}
	ev.Summary = fmt.Sprintf("%s holds %s, read as %s", shown(r, rel), plural.Count(int(c.total), "byte"), format)
	note := func(why string) {
		fact["overflow"] = true
		fact["overflow_reason"] = why
		ev.Summary += "; " + why
	}
	bad := func(why string) {
		fact["parse_error"] = why
		ev.Summary += "; " + why
	}
	if cut && format != formatText && format != formatLines {
		note(fmt.Sprintf("the file holds %d bytes, past the %d the driver parses, so the fact has no %s", c.total, keepBytes, format))
		ev.ResponseExcerpt = excerpt(head, format)
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	if cut {
		head = trimRune(head)
	}
	if at, ok := invalidUTF8(head); !ok {
		bad(fmt.Sprintf("the file isn't UTF-8 text: byte %d isn't valid UTF-8", at))
		return protocol.CallResult{Fact: fact, Evidence: ev}, nil
	}
	switch format {
	case formatText:
		fact["text"] = string(head)
		fact["text_truncated"] = cut
		if cut {
			note(fmt.Sprintf("the file holds %d bytes, past the %d kept", c.total, keepBytes))
		}
	case formatLines:
		lines := splitLines(head, cut)
		fact["lines"] = lines
		if cut {
			note(fmt.Sprintf("the file holds %d bytes, past the %d read, so only the %d lines that end before the cut are listed", c.total, keepBytes, len(lines)))
		}
	case formatJSON:
		if v, err := parseJSON(head); err != nil {
			bad("it isn't one strict JSON value: " + err.Error())
		} else {
			fact["json"] = v
		}
	case formatJSONL:
		if v, err := jsonl.Parse(head, jsonLine); err != nil {
			bad("it isn't JSON Lines: " + err.Error())
		} else {
			fact["jsonl"] = v.Records
			if v.HasTail {
				fact["jsonl_tail"] = v.Tail
			}
		}
	case formatYAML:
		if v, err := parseYAML(head); err != nil {
			bad("it isn't strict YAML: " + err.Error())
		} else {
			fact["yaml"] = v
		}
	case formatDotenv:
		if v, err := parseDotenv(head); err != nil {
			bad("it isn't a .env file the driver reads: " + err.Error())
		} else {
			fact["dotenv"] = v
		}
	}
	ev.ResponseExcerpt = excerpt(head, format)
	return protocol.CallResult{Fact: fact, Evidence: ev}, nil
}

func trimRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax-1 && len(b) > 0; i++ {
		if r, size := utf8.DecodeLastRune(b); r != utf8.RuneError || size != 1 {
			break
		}
		b = b[:len(b)-1]
	}
	return b
}

func invalidUTF8(b []byte) (int, bool) {
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			return i, false
		}
		i += size
	}
	return 0, true
}

func splitLines(b []byte, cut bool) []any {
	s := string(b)
	if cut {
		s = s[:strings.LastIndexByte(s, '\n')+1]
	}
	out := []any{}
	if s == "" {
		return out
	}
	for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
		out = append(out, l)
	}
	return out
}

func excerpt(b []byte, format string) string {
	if format == formatDotenv {
		return "a .env file's values aren't shown in the excerpt"
	}
	if len(b) > excerptBytes {
		b = trimRune(b[:excerptBytes])
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\r' && r != '\t' && unicode.IsControl(r) {
			return '�'
		}
		return r
	}, strings.ToValidUTF8(string(b), "�"))
}
