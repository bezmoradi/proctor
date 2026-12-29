package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"

	"proctor/internal/proof"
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
	module  string
	modules []string
	walked  map[string]bool
	out     []symbolFile
	others  []string
	holdsGo map[string]bool
	cgo     bool
	short   error
}

func (r *Reader) symbolsIn(ctx context.Context, root, module string) ([]symbolFile, error) {
	r.sweeping.Lock()
	defer r.sweeping.Unlock()
	if files, done := r.symbols[root]; done {
		return files, nil
	}
	w := &sweeper{module: module, walked: map[string]bool{}, holdsGo: map[string]bool{}}
	folders, err := r.localModules(ctx, root)
	if err = proof.MarkScarcity(err); !lasting(ctx, err) {
		return nil, err
	}
	if err != nil {
		w.out = append(w.out, symbolFile{path: filepath.Join(root, "go.mod"), unjudged: fmt.Sprintf("names modules that Proctor can't list (%v)", err)})
	}
	files := w.sweep(append([]string{root}, folders...))
	if w.short != nil {
		return nil, w.short
	}
	if r.symbols == nil {
		r.symbols = map[string][]symbolFile{}
	}
	r.symbols[root] = files
	return files, nil
}

type moduleFile struct {
	Use     []struct{ DiskPath string }
	Replace []struct {
		New struct{ Path, Version string }
	}
}

func (r *Reader) localModules(ctx context.Context, root string) ([]string, error) {
	text, err := r.goCommand(ctx, root, nil, "env", "GOWORK", "GOFLAGS")
	if err != nil {
		return nil, err
	}
	work, flags, _ := strings.Cut(string(text), "\n")
	if strings.Contains(flags, "-modfile") {
		return nil, errors.New("GOFLAGS names another go.mod")
	}
	modules := []string{root}
	var out []string
	if work != "" && work != "off" {
		used, replaced, err := r.foldersIn(ctx, "work", work)
		if err != nil {
			return nil, err
		}
		modules, out = append(modules, used...), append(used, replaced...)
	}
	for _, module := range modules {
		file := filepath.Join(module, "go.mod")
		if _, err := os.Stat(file); os.IsNotExist(err) {
			continue
		}
		_, replaced, err := r.foldersIn(ctx, "mod", file)
		if err != nil {
			return nil, err
		}
		out = append(out, replaced...)
	}
	return out, nil
}

func (r *Reader) foldersIn(ctx context.Context, kind, file string) (used, replaced []string, err error) {
	dir := filepath.Dir(file)
	text, err := r.goCommand(ctx, dir, nil, kind, "edit", "-json", file)
	if err != nil {
		return nil, nil, err
	}
	var m moduleFile
	if err := json.Unmarshal(text, &m); err != nil {
		return nil, nil, err
	}
	at := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(dir, p)
	}
	for _, u := range m.Use {
		used = append(used, at(u.DiskPath))
	}
	for _, r := range m.Replace {
		if r.New.Version == "" {
			replaced = append(replaced, at(r.New.Path))
		}
	}
	return used, replaced, nil
}

func (w *sweeper) sweep(modules []string) []symbolFile {
	for _, m := range modules {
		w.modules = append(w.modules, realPath(m))
	}
	for _, m := range modules {
		if _, err := os.Lstat(m); !os.IsNotExist(err) {
			w.walk(m)
		}
	}
	for _, p := range w.others {
		if besideGo := w.holdsGo[filepath.Dir(p)]; besideGo || w.cgo {
			w.otherFile(p, besideGo)
		}
	}
	return w.out
}

func realPath(p string) string {
	if way, err := filepath.EvalSymlinks(p); err == nil {
		return way
	}
	return p
}

func (w *sweeper) walk(folder string) {
	top := realPath(folder)
	_ = filepath.WalkDir(top, func(at string, d fs.DirEntry, err error) error {
		p := filepath.Join(folder, strings.TrimPrefix(at, top))
		switch {
		case err != nil && d != nil && d.IsDir() && os.IsPermission(err):
			return fs.SkipDir
		case err != nil:
			w.unread(p, err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			if !w.enters(at) {
				return fs.SkipDir
			}
			return nil
		case d.Type()&fs.ModeSymlink != 0:
			if to, err := os.Stat(p); err == nil && to.IsDir() {
				w.walk(p)
				return nil
			}
		}
		switch kind := filepath.Ext(p); {
		case kind == ".go":
			w.goFile(p)
		case kind == ".s", slices.Contains(objectFiles, kind), slices.Contains(swigFiles, kind):
			w.others = append(w.others, p)
		}
		return nil
	})
}

func (w *sweeper) enters(dir string) bool {
	if w.walked[dir] {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, "go.mod")); !os.IsNotExist(err) && !slices.Contains(w.modules, dir) {
		return false
	}
	w.walked[dir] = true
	return true
}

func (w *sweeper) unread(p string, err error) {
	if err = proof.MarkScarcity(err); proof.IsScarcity(err) {
		w.short = err
		return
	}
	w.out = append(w.out, symbolFile{path: p, unjudged: "can't be read"})
}

func (w *sweeper) read(p string) ([]byte, bool) {
	data, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		w.unread(p, err)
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
		w.assembly(&f, filepath.Dir(p), data, 0, map[string]bool{})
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

func (w *sweeper) assembly(f *symbolFile, dir string, data []byte, includedAt int, seen map[string]bool) {
	var s scanner.Scanner
	s.Init(bytes.NewReader(data))
	s.Mode = scanner.GoTokens &^ scanner.ScanRawStrings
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
			w.include(f, dir, text, line, seen)
		case t == scanner.Ident && strings.ContainsRune(text, middleDot):
			f.uses = append(f.uses, symbolUse{symbol: plainSymbol(text), line: line})
		}
		including = t == scanner.Ident && text == "include"
	}
}

func (w *sweeper) include(f *symbolFile, dir, quoted string, line int, seen map[string]bool) {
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
		w.assembly(f, dir, data, line, seen)
	case proof.IsScarcity(proof.MarkScarcity(err)):
		w.short = proof.MarkScarcity(err)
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

func (r *Reader) writerOf(ctx context.Context, s *source, v *types.Var) (writer, error) {
	root, module := s.listed.Dir, v.Pkg().Path()
	if m := s.listed.Module; m != nil && m.Dir != "" {
		root, module = m.Dir, m.Path
	}
	files, err := r.symbolsIn(ctx, root, module)
	if err != nil {
		return writer{}, err
	}
	var out writer
	home := realPath(s.listed.Dir)
	for _, f := range files {
		dir := filepath.Dir(f.path)
		own := realPath(dir) == home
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
			listed, err = r.ignoredIn(ctx, dir)
		}
		if err = proof.MarkScarcity(err); !lasting(ctx, err) {
			return writer{}, err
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
		if err != nil {
			out.why += fmt.Sprintf(", unless the build leaves it out, which Proctor can't tell: %v", err)
		}
		return out, nil
	}
	return out, nil
}

func (r *Reader) ignoredIn(ctx context.Context, dir string) (listing, error) {
	var l listing
	text, err := r.goCommand(ctx, dir, nil, "list", "-e", "-json=IgnoredGoFiles,IgnoredOtherFiles", "--", ".")
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(text, &l); err != nil {
		return listing{}, fmt.Errorf("go list gave an answer that can't be read: %w", err)
	}
	return l, nil
}
