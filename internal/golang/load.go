package golang

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	listLimit  = 10 * time.Minute
	listOutput = "{{.ImportPath}}\t{{.Export}}"
)

func (r *Reader) loadPackage(ctx context.Context, folder string) (*source, error) {
	s := &source{folder: folder, files: token.NewFileSet()}
	dir := filepath.Join(r.root, filepath.FromSlash(folder))
	host := build.Default
	host.GOOS, host.GOARCH = runtime.GOOS, runtime.GOARCH
	pkg, err := host.ImportDir(dir, 0)
	if _, none := errors.AsType[*build.NoGoError](err); none {
		return nil, refuse("the folder %s holds no Go package for %s; %s", s.shown(), platform, functionForm)
	}
	if err != nil {
		return nil, fmt.Errorf("the package in %s can't be read: %s", s.shown(), strings.ReplaceAll(err.Error(), dir+string(filepath.Separator), ""))
	}
	if len(pkg.CgoFiles) > 0 {
		return nil, fmt.Errorf("the package in %s uses cgo (%s), which isn't supported yet", s.shown(), pkg.CgoFiles[0])
	}
	for _, name := range pkg.GoFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(s.files, path.Join(folder, name), data, parser.SkipObjectResolution)
		if err != nil {
			return nil, s.uncompiled(err)
		}
		s.syntax = append(s.syntax, f)
	}
	exports, err := exportFiles(ctx, dir, s.imports())
	if err != nil {
		return nil, fmt.Errorf("the imports of the package in %s can't be read: %w", s.shown(), err)
	}
	if err := s.check(exports); err != nil {
		return nil, s.uncompiled(err)
	}
	return s, nil
}

func (s *source) uncompiled(err error) error {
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

func exportFiles(ctx context.Context, dir string, imports []string) (map[string]string, error) {
	if len(imports) == 0 {
		return nil, nil
	}
	limited, cancel := context.WithTimeout(ctx, listLimit)
	defer cancel()
	cmd := exec.CommandContext(limited, "go", append([]string{"list", "-export", "-f", listOutput, "--"}, imports...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return nil, errors.New("it was interrupted")
	case limited.Err() != nil:
		return nil, fmt.Errorf("go list didn't end within %s", listLimit)
	case err != nil && stderr.Len() > 0:
		return nil, fmt.Errorf("go list: %s", strings.TrimSpace(stderr.String()))
	case err != nil:
		return nil, fmt.Errorf("go list: %w", err)
	}
	out := map[string]string{}
	for line := range strings.Lines(stdout.String()) {
		p, file, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			return nil, fmt.Errorf("go list gave a line that can't be read: %q", line)
		}
		out[p] = file
	}
	return out, nil
}
