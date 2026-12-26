package golang

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"proctor/internal/proof"
)

const functionForm = "give a function's folder from the repository's top level and its name, such as internal/billing.Charge"

var platform = runtime.GOOS + "/" + runtime.GOARCH

type Reader struct {
	root     string
	packages map[string]loaded
}

type loaded struct {
	source *source
	err    error
}

type source struct {
	folder string
	files  *token.FileSet
	syntax []*ast.File
	info   *types.Info
	types  *types.Package
}

func NewReader(root string) *Reader {
	return &Reader{root: root, packages: map[string]loaded{}}
}

func refuse(format string, args ...any) error {
	return &proof.Refusal{Rule: proof.RuleFunction, Message: fmt.Sprintf(format, args...)}
}

func (r *Reader) Function(ctx context.Context, name string) (proof.Function, error) {
	folder, function, ok := strings.CutLast(name, ".")
	if !ok || !token.IsIdentifier(function) || function == "_" {
		return proof.Function{}, refuse("%q doesn't name a function; %s", name, functionForm)
	}
	if owner, _, nested := strings.CutLast(folder, "."); nested && r.checkFolder(folder) != nil && r.checkFolder(owner) == nil {
		return proof.Function{}, refuse("%s names a method or a field, and only a function can be proven; %s", name, functionForm)
	}
	src, err := r.load(ctx, folder)
	if err != nil {
		return proof.Function{}, err
	}
	decl, err := src.find(function)
	if err != nil {
		return proof.Function{}, err
	}
	return src.translate(decl)
}

func (r *Reader) load(ctx context.Context, folder string) (*source, error) {
	if l, done := r.packages[folder]; done {
		return l.source, l.err
	}
	var l loaded
	if l.err = r.checkFolder(folder); l.err == nil {
		l.source, l.err = r.loadPackage(ctx, folder)
	}
	r.packages[folder] = l
	return l.source, l.err
}

func (r *Reader) checkFolder(folder string) error {
	if folder == "" {
		return nil
	}
	if !fs.ValidPath(folder) || folder == "." || strings.Contains(folder, `\`) {
		return refuse("%q isn't a clean path to a folder inside the repository; %s", folder, functionForm)
	}
	at := r.root
	for part := range strings.SplitSeq(folder, "/") {
		entries, err := os.ReadDir(at)
		if err != nil {
			return fmt.Errorf("looking for the folder %s: %w", folder, err)
		}
		found := false
		for _, e := range entries {
			found = found || e.Name() == part && e.IsDir()
		}
		if !found {
			return refuse("there is no folder %s; %s", folder, functionForm)
		}
		at = filepath.Join(at, part)
	}
	return nil
}

func (s *source) shown() string {
	if s.folder == "" {
		return "the repository's top level"
	}
	return s.folder
}

func (s *source) find(name string) (*ast.FuncDecl, error) {
	receiver := ""
	for _, f := range s.syntax {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != name {
				continue
			}
			if fd.Recv == nil && name != "init" {
				return fd, nil
			}
			if fd.Recv != nil && receiver == "" {
				receiver = types.ExprString(fd.Recv.List[0].Type)
			}
		}
	}
	if o := s.types.Scope().Lookup(name); o != nil {
		return nil, refuse("%s in %s is a %s, not a function; %s", name, s.shown(), kind(o), functionForm)
	}
	if receiver != "" {
		return nil, refuse("%s in %s is a method of %s, and only a function can be proven; name a function that isn't a method", name, s.shown(), receiver)
	}
	return nil, refuse("the package in %s has no function %s on %s; %s", s.shown(), name, platform, functionForm)
}

func kind(o types.Object) string {
	switch o.(type) {
	case *types.Const:
		return "constant"
	case *types.TypeName:
		return "type"
	}
	return "variable"
}

func (s *source) place(p token.Pos) proof.Place {
	at := s.files.PositionFor(p, false)
	return proof.Place{File: at.Filename, Line: at.Line}
}
