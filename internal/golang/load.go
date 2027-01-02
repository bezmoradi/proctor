package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"proctor/internal/proof"
)

const (
	listedFields = "Dir,ImportPath,GoFiles,CgoFiles,IgnoredGoFiles,IgnoredOtherFiles,TestGoFiles,XTestGoFiles,Module,Error"
	otherFields  = "Dir,ImportPath,GoFiles,CgoFiles,IgnoredGoFiles,IgnoredOtherFiles,Module,Export"
)

var sizes = types.SizesFor("gc", runtime.GOARCH)

var errInterrupted = errors.New("it was interrupted")

type listing struct {
	Dir, ImportPath                                                                 string
	GoFiles, CgoFiles, IgnoredGoFiles, IgnoredOtherFiles, TestGoFiles, XTestGoFiles []string
	Module                                                                          *struct{ Path, Dir, GoVersion string }
	Export                                                                          string
	Error                                                                           *struct{ Err string }
}

func (r *Reader) loadPackage(ctx context.Context, folder string) (*source, error) {
	s := newSource(folder)
	dir := filepath.Join(r.root, filepath.FromSlash(folder))
	tools, err := r.toolchain(ctx, dir)
	if err != nil {
		return nil, s.unread(err)
	}
	s.goFlags = tools.GOFLAGS
	if err := s.list(ctx, r, dir); err != nil {
		return nil, err
	}
	if err := s.parse(); err != nil {
		return nil, s.uncompiled(err, tools)
	}
	listed, err := r.listImports(ctx, dir, s.imports())
	if err != nil {
		return nil, refusedByGo(fmt.Errorf("the imports of the package in %s can't be read: %w", s.shown(), err))
	}
	s.others = &others{from: s, listed: listed, sources: map[string]*source{}}
	if err := s.check(); err != nil {
		return nil, s.uncompiled(err, tools)
	}
	if err := s.translating(ctx, r, s.translateAll); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *source) translating(ctx context.Context, r *Reader, translate func()) error {
	o := s.others
	o.short = nil
	o.writer = func(from *source, v *types.Var) writer {
		w, err := r.writerOf(ctx, from, v)
		if err != nil {
			o.short = err
		}
		return w
	}
	translate()
	return o.short
}

func newSource(folder string) *source {
	return &source{folder: folder, files: token.NewFileSet(), layouts: map[types.Type]layout{}, fitting: map[types.Type]bool{}, texts: map[string][]byte{}, declared: map[string]*ast.FuncDecl{}}
}

func (s *source) parse() error {
	for _, name := range s.listed.GoFiles {
		data, err := os.ReadFile(filepath.Join(s.listed.Dir, name))
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(s.files, path.Join(s.folder, name), data, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		s.syntax, s.texts[path.Join(s.folder, name)] = append(s.syntax, f), data
		for _, d := range f.Decls {
			if decl, ok := d.(*ast.FuncDecl); ok && decl.Name.Name != "_" && (decl.Recv != nil || decl.Name.Name != "init") {
				s.declared[declKey(decl)] = decl
			}
		}
	}
	return nil
}

func (s *source) list(ctx context.Context, r *Reader, dir string) error {
	text, err := r.goCommand(ctx, dir, nil, "list", "-e", "-json="+listedFields, "--", ".")
	if err != nil {
		return s.unread(err)
	}
	if err := json.Unmarshal(text, &s.listed); err != nil {
		return s.unread(fmt.Errorf("go list gave an answer that can't be read: %w", err))
	}
	l := s.listed
	compiled, tests := len(l.GoFiles)+len(l.CgoFiles), len(l.TestGoFiles)+len(l.XTestGoFiles)
	switch {
	case compiled == 0 && tests > 0:
		return refuse("the folder %s holds only tests for %s, and a function of a test can't be proven; %s", s.shown(), platform, functionForm)
	case compiled == 0 && (len(l.IgnoredGoFiles) > 0 || !holdsGo(dir)):
		return refuse("the folder %s holds no Go package for %s; %s", s.shown(), platform, functionForm)
	case l.Error != nil:
		return s.unread(goRefusal(oneLineOf(strings.ReplaceAll(l.Error.Err, dir+string(filepath.Separator), ""))))
	case len(l.CgoFiles) > 0:
		return fmt.Errorf("the package in %s uses cgo (%s), which isn't supported yet", s.shown(), l.CgoFiles[0])
	case compiled == 0 || l.Dir == "" || l.ImportPath == "":
		return s.unread(errors.New("go list named no files for it"))
	}
	if l.Module != nil && l.Module.GoVersion != "" {
		s.version = "go" + l.Module.GoVersion
	}
	if newerLanguage(s.version) {
		return s.unread(fmt.Errorf("its module is written for %s, and this proctor was built with %s, which can't check newer code; use a newer proctor", s.version, ownVersion()))
	}
	return nil
}

func holdsGo(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasSuffix(e.Name(), ".go") })
}

func (s *source) unread(err error) error {
	return refusedByGo(fmt.Errorf("the package in %s can't be read: %w", s.shown(), err))
}

func refusedByGo(err error) error {
	if _, refused := errors.AsType[goRefusal](err); refused {
		return proof.Unbuilt{Err: err}
	}
	return err
}

func (s *source) uncompiled(err error, tools toolchain) error {
	if tools.newer() {
		return proof.Unbuilt{Err: fmt.Errorf("the package in %s can't be checked: %w; the go command is %s, and this proctor was built with %s, which may not know newer code; use a newer proctor", s.shown(), err, tools.GOVERSION, ownVersion())}
	}
	return proof.Unbuilt{Err: fmt.Errorf("the package in %s doesn't compile: %w", s.shown(), err)}
}

func (s *source) imports() []string {
	var out []string
	for _, f := range s.syntax {
		for _, i := range f.Imports {
			if p, err := strconv.Unquote(i.Path.Value); err == nil && p != "unsafe" {
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *source) check() error {
	var first error
	conf := types.Config{
		GoVersion: s.version,
		Importer: importer.ForCompiler(s.files, "gc", func(p string) (io.ReadCloser, error) {
			file := s.others.listed[p].Export
			if file == "" {
				return nil, fmt.Errorf("go list gave no compiled form of %s", p)
			}
			return os.Open(file)
		}),
		Sizes: sizes,
		Error: func(err error) {
			if first == nil {
				first = err
			}
		},
	}
	s.info = &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Scopes: map[ast.Node]*types.Scope{}}
	pkg, err := conf.Check(s.listed.ImportPath, s.files, s.syntax, s.info)
	if first != nil {
		return s.located(first)
	}
	s.types = pkg
	return err
}

func (s *source) located(err error) error {
	if e, ok := errors.AsType[types.Error](err); ok {
		at := s.files.PositionFor(e.Pos, false)
		return fmt.Errorf("%s:%d:%d: %s", at.Filename, at.Line, at.Column, e.Msg)
	}
	return err
}

func (r *Reader) listImports(ctx context.Context, dir string, imports []string) (map[string]listing, error) {
	out := map[string]listing{}
	if len(imports) == 0 {
		return out, nil
	}
	text, err := r.goCommand(ctx, dir, nil, append([]string{"list", "-export", "-deps", "-json=" + otherFields, "--"}, imports...)...)
	if err != nil {
		return nil, err
	}
	for in := json.NewDecoder(bytes.NewReader(text)); ; {
		var l listing
		err := in.Decode(&l)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("go list gave an answer that can't be read: %w", err)
		}
		out[l.ImportPath] = l
	}
}
