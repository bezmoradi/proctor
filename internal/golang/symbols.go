package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/types"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/scanner"
	"unicode"
)

const (
	linkname  = "//go:linkname"
	middleDot = '·'
	slashSign = '∕'
)

var (
	goHeaders   = []string{"go_asm.h", "textflag.h", "funcdata.h", "asm_amd64.h", "asm_ppc64x.h", "asm_riscv64.h"}
	objectFiles = []string{".syso", ".S", ".sx", ".c", ".cc", ".cpp", ".cxx", ".m", ".h", ".hh", ".hpp", ".hxx", ".f", ".F", ".for", ".f90"}
	swigFiles   = []string{".swig", ".swigcxx"}
)

type symbolUse struct {
	symbol string
	line   int
	local  bool
}

type symbolFile struct {
	path     string
	uses     []symbolUse
	unjudged string
	raw      bool
	text     []byte
}

type writer struct{ why, leftOut string }

type sweeper struct {
	root, module string
	used         func() (folders []string, known bool)
	out          []symbolFile
	others       []string
	holdsGo      map[string]bool
	cgo          bool
}

func (r *Reader) symbolsIn(ctx context.Context, root, module string) []symbolFile {
	r.sweeping.Lock()
	defer r.sweeping.Unlock()
	if files, done := r.symbols[root]; done {
		return files
	}
	w := &sweeper{root: root, module: module, holdsGo: map[string]bool{},
		used: sync.OnceValues(func() ([]string, bool) { return r.modulesOf(ctx, root) })}
	files := w.sweep()
	if r.symbols == nil {
		r.symbols = map[string][]symbolFile{}
	}
	r.symbols[root] = files
	return files
}

func (r *Reader) modulesOf(ctx context.Context, root string) (folders []string, known bool) {
	text, err := r.goCommand(ctx, root, nil, "list", "-m", "-f", "{{.Dir}}", "all")
	if err != nil {
		return nil, false
	}
	return strings.Split(strings.TrimSpace(string(text)), "\n"), true
}

func (w *sweeper) sweep() []symbolFile {
	_ = filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			w.out = append(w.out, symbolFile{path: p, unjudged: "can't be read"})
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			if p != w.root && (strings.HasPrefix(d.Name(), ".") || w.unusedModule(p)) {
				return fs.SkipDir
			}
			return nil
		}
		switch kind := filepath.Ext(p); {
		case kind == ".go":
			w.goFile(p)
		case kind == ".s", slices.Contains(objectFiles, kind), slices.Contains(swigFiles, kind):
			w.others = append(w.others, p)
		}
		return nil
	})
	for _, p := range w.others {
		if besideGo := w.holdsGo[filepath.Dir(p)]; besideGo || w.cgo {
			w.otherFile(p, besideGo)
		}
	}
	return w.out
}

func (w *sweeper) unusedModule(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, "go.mod")); os.IsNotExist(err) {
		return false
	}
	folders, known := w.used()
	return known && !slices.Contains(folders, dir)
}

func (w *sweeper) read(p string) ([]byte, bool) {
	data, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		w.out = append(w.out, symbolFile{path: p, unjudged: "can't be read"})
	}
	return data, err == nil
}

func (w *sweeper) goFile(p string) {
	w.holdsGo[filepath.Dir(p)] = true
	if strings.HasSuffix(p, "_test.go") {
		return
	}
	data, ok := w.read(p)
	if !ok {
		return
	}
	w.cgo = w.cgo || bytes.Contains(data, []byte(`"C"`))
	if uses := linknames(data); len(uses) > 0 {
		w.out = append(w.out, symbolFile{path: p, uses: uses})
	}
}

func (w *sweeper) otherFile(p string, besideGo bool) {
	kind := filepath.Ext(p)
	if besideGo && slices.Contains(swigFiles, kind) {
		w.out = append(w.out, symbolFile{path: p, raw: true, unjudged: "is turned into Go code that Proctor doesn't read"})
		return
	}
	data, ok := w.read(p)
	if !ok {
		return
	}
	f := symbolFile{path: p}
	if besideGo && kind == ".s" {
		f.assembly(filepath.Dir(p), data, 0, map[string]bool{})
		if len(f.uses) > 0 || f.unjudged != "" {
			w.out = append(w.out, f)
		}
		return
	}
	if f.raw, f.text = true, data; f.names("main.") || f.names(w.module+".") || bytes.Contains(data, []byte(w.module+"/")) {
		w.out = append(w.out, f)
	}
}

func (f symbolFile) names(symbol string) bool {
	return bytes.Contains(f.text, []byte(symbol)) || bytes.Contains(f.text, []byte(escapedSymbol(symbol)))
}

func linknames(data []byte) []symbolUse {
	if !bytes.Contains(data, []byte(linkname)) {
		return nil
	}
	var out []symbolUse
	for i, line := range strings.Split(string(data), "\n") {
		_, directive, found := strings.Cut(line, linkname)
		names := strings.Fields(directive)
		if !found || len(names) == 0 {
			continue
		}
		out = append(out, symbolUse{symbol: names[0], line: i + 1, local: true})
		if len(names) > 1 {
			out = append(out, symbolUse{symbol: plainSymbol(names[1]), line: i + 1})
		}
	}
	return out
}

func plainSymbol(name string) string {
	name = strings.NewReplacer(string(slashSign), "/", string(middleDot), ".").Replace(name)
	if plain, err := url.PathUnescape(name); err == nil {
		return plain
	}
	return name
}

func (f *symbolFile) assembly(dir string, data []byte, includedAt int, seen map[string]bool) {
	var s scanner.Scanner
	s.Init(bytes.NewReader(data))
	s.Error = func(*scanner.Scanner, string) {}
	s.IsIdentRune = func(ch rune, i int) bool {
		return unicode.IsLetter(ch) || ch == '_' || ch == middleDot || ch == slashSign || i > 0 && unicode.IsDigit(ch)
	}
	including := false
	for t := s.Scan(); t != scanner.EOF; t = s.Scan() {
		line, text := s.Line, s.TokenText()
		if includedAt > 0 {
			line = includedAt
		}
		switch {
		case including && t == scanner.String:
			f.include(dir, text, line, seen)
		case t == scanner.Ident && strings.ContainsRune(text, middleDot):
			f.uses = append(f.uses, symbolUse{symbol: plainSymbol(text), line: line})
		}
		including = t == scanner.Ident && text == "include"
	}
}

func (f *symbolFile) include(dir, quoted string, line int, seen map[string]bool) {
	name, err := strconv.Unquote(quoted)
	if err != nil || seen[name] {
		return
	}
	seen[name] = true
	at := name
	if !filepath.IsAbs(at) {
		at = filepath.Join(dir, name)
	}
	data, err := os.ReadFile(at)
	switch {
	case err == nil:
		f.assembly(dir, data, line, seen)
	case !slices.Contains(goHeaders, name) && f.unjudged == "":
		f.unjudged = fmt.Sprintf("includes %q, which Proctor can't read", name)
	}
}

func (f symbolFile) reaches(o *types.Var, own bool) (line int, why string) {
	names := []string{o.Pkg().Path() + "." + o.Name()}
	if o.Pkg().Name() == "main" {
		names = append(names, "main."+o.Name())
	}
	for _, u := range f.uses {
		if own && (u.local && u.symbol == o.Name() || !u.local && u.symbol == "."+o.Name()) || !u.local && slices.Contains(names, u.symbol) {
			return u.line, "could change it"
		}
	}
	if f.unjudged != "" && (own || !f.raw) {
		return 0, f.unjudged + ", so it could change it"
	}
	if !f.raw {
		return 0, ""
	}
	if slices.ContainsFunc(names, f.names) {
		return 0, "could change it"
	}
	return 0, ""
}

func escapedSymbol(name string) string {
	folder, last := "", name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		folder, last = name[:i+1], name[i+1:]
	}
	i := strings.LastIndex(last, ".")
	return folder + strings.ReplaceAll(last[:i], ".", "%2e") + last[i:]
}

func (r *Reader) writerOf(ctx context.Context, s *source, v *types.Var) writer {
	root, module := s.listed.Dir, v.Pkg().Path()
	if m := s.listed.Module; m != nil && m.Dir != "" {
		root, module = m.Dir, m.Path
	}
	var out writer
	for _, f := range r.symbolsIn(ctx, root, module) {
		dir := filepath.Dir(f.path)
		own := dir == s.listed.Dir
		line, why := f.reaches(v, own)
		if why == "" {
			continue
		}
		shown := filepath.Base(f.path)
		if way, err := filepath.Rel(root, f.path); err == nil && !own {
			shown = filepath.ToSlash(way)
		}
		listed := s.listed
		if !own {
			listed = r.ignoredIn(ctx, dir)
		}
		if name := filepath.Base(f.path); slices.Contains(listed.IgnoredGoFiles, name) || slices.Contains(listed.IgnoredOtherFiles, name) {
			if out.leftOut == "" {
				out.leftOut = shown
			}
			continue
		}
		if line > 0 {
			shown += ":" + strconv.Itoa(line)
		}
		out.why = shown + " " + why
		return out
	}
	return out
}

func (r *Reader) ignoredIn(ctx context.Context, dir string) listing {
	var l listing
	text, err := r.goCommand(ctx, dir, nil, "list", "-e", "-json=IgnoredGoFiles,IgnoredOtherFiles", "--", ".")
	if err != nil || json.Unmarshal(text, &l) != nil {
		return listing{}
	}
	return l
}
