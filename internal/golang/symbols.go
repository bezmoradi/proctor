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
}

type writer struct{ why, leftOut string }

func (r *Reader) symbolsIn(root string) []symbolFile {
	r.sweeping.Lock()
	defer r.sweeping.Unlock()
	if files, done := r.symbols[root]; done {
		return files
	}
	files := sweep(root)
	if r.symbols == nil {
		r.symbols = map[string][]symbolFile{}
	}
	r.symbols[root] = files
	return files
}

func sweep(root string) []symbolFile {
	var out []symbolFile
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			out = append(out, symbolFile{path: p, unjudged: "can't be read"})
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if f, holds := symbolsOf(p); holds {
			out = append(out, f)
		}
		return nil
	})
	return out
}

func symbolsOf(p string) (f symbolFile, holds bool) {
	f.path = p
	kind := filepath.Ext(p)
	switch {
	case slices.Contains(swigFiles, kind):
		f.raw, f.unjudged = true, "is turned into Go code that Proctor doesn't read"
		return f, true
	case slices.Contains(objectFiles, kind):
		f.raw = true
		return f, true
	case kind != ".go" && kind != ".s" || strings.HasSuffix(p, "_test.go"):
		return f, false
	}
	data, err := os.ReadFile(p)
	switch {
	case os.IsNotExist(err):
		return f, false
	case err != nil:
		f.unjudged = "can't be read"
		return f, true
	case kind == ".go":
		f.uses = linknames(data)
		return f, len(f.uses) > 0
	}
	f.assembly(filepath.Dir(p), data, 0, map[string]bool{})
	return f, len(f.uses) > 0 || f.unjudged != ""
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
		line, text := s.Position.Line, s.TokenText()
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
	data, err := os.ReadFile(f.path)
	if err != nil {
		return 0, "can't be read, so it could change it"
	}
	for _, name := range names {
		if bytes.Contains(data, []byte(name)) || bytes.Contains(data, []byte(escapedSymbol(name))) {
			return 0, "could change it"
		}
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
	root := s.listed.Dir
	if m := s.listed.Module; m != nil && m.Dir != "" {
		root = m.Dir
	}
	var out writer
	for _, f := range r.symbolsIn(root) {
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
