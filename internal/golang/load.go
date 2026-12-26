package golang

import (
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
)

const (
	listedFields = "Dir,ImportPath,GoFiles,CgoFiles,IgnoredGoFiles,TestGoFiles,XTestGoFiles,Module,Error"
	listedImport = "{{.ImportPath}}\t{{.Export}}"
)

var errInterrupted = errors.New("it was interrupted")

type listing struct {
	Dir, ImportPath                                              string
	GoFiles, CgoFiles, IgnoredGoFiles, TestGoFiles, XTestGoFiles []string
	Module                                                       *struct{ GoVersion string }
	Error                                                        *struct{ Err string }
}

func (r *Reader) loadPackage(ctx context.Context, folder string) (*source, error) {
	s := &source{folder: folder, files: token.NewFileSet()}
	dir := filepath.Join(r.root, filepath.FromSlash(folder))
	tools, err := r.toolchain(ctx, dir)
	if err != nil {
		return nil, s.unread(err)
	}
	if err := s.list(ctx, r, dir); err != nil {
		return nil, err
	}
	for _, name := range s.listed.GoFiles {
		data, err := os.ReadFile(filepath.Join(s.listed.Dir, name))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(s.files, path.Join(folder, name), data, parser.SkipObjectResolution)
		if err != nil {
			return nil, s.uncompiled(err, tools)
		}
		s.syntax = append(s.syntax, f)
	}
	exports, err := r.exportFiles(ctx, dir, s.imports())
	if err != nil {
		return nil, fmt.Errorf("the imports of the package in %s can't be read: %w", s.shown(), err)
	}
	if err := s.check(exports); err != nil {
		return nil, s.uncompiled(err, tools)
	}
	s.translateAll()
	return s, nil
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
		return s.unread(errors.New(oneLineOf(strings.ReplaceAll(l.Error.Err, dir+string(filepath.Separator), ""))))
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
	return fmt.Errorf("the package in %s can't be read: %w", s.shown(), err)
}

func (s *source) uncompiled(err error, tools toolchain) error {
	if tools.newer() {
		return fmt.Errorf("the package in %s can't be checked: %w; the go command is %s, and this proctor was built with %s, which may not know newer code; use a newer proctor", s.shown(), err, tools.GOVERSION, ownVersion())
	}
	return fmt.Errorf("the package in %s doesn't compile: %w", s.shown(), err)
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

func (s *source) check(exports map[string]string) error {
	var first error
	conf := types.Config{
		GoVersion: s.version,
		Importer: importer.ForCompiler(s.files, "gc", func(p string) (io.ReadCloser, error) {
			file := exports[p]
			if file == "" {
				return nil, fmt.Errorf("go list gave no compiled form of %s", p)
			}
			return os.Open(file)
		}),
		Sizes: types.SizesFor("gc", runtime.GOARCH),
		Error: func(err error) {
			if first == nil {
				first = err
			}
		},
	}
	s.info = &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	pkg, err := conf.Check(s.syntax[0].Name.Name, s.files, s.syntax, s.info)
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

func (r *Reader) exportFiles(ctx context.Context, dir string, imports []string) (map[string]string, error) {
	if len(imports) == 0 {
		return nil, nil
	}
	text, err := r.goCommand(ctx, dir, nil, append([]string{"list", "-export", "-f", listedImport, "--"}, imports...)...)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(string(text)) {
		p, file, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			return nil, fmt.Errorf("go list gave a line that can't be read: %q", line)
		}
		out[p] = file
	}
	return out, nil
}
