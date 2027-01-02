package golang

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"proctor/internal/proof"
)

const functionForm = "give a function's folder from the repository's top level and its name, such as internal/billing.Charge"

var platform = runtime.GOOS + "/" + runtime.GOARCH

type Reader struct {
	root      string
	goProgram string
	turn      *sync.Mutex
	mu        sync.Mutex
	packages  map[string]*loaded
	folder    string
	sweeping  sync.Mutex
	symbols   map[string][]symbolFile
}

type loaded struct {
	sync.Mutex
	source *source
	err    error
}

type source struct {
	folder     string
	version    string
	goFlags    string
	listed     listing
	files      *token.FileSet
	syntax     []*ast.File
	texts      map[string][]byte
	info       *types.Info
	types      *types.Package
	layouts    map[types.Type]layout
	fitting    map[types.Type]bool
	declared   map[string]*ast.FuncDecl
	keeps      map[types.Object]string
	others     *others
	translated map[string]translation
	built      *program
	buildErr   error
}

func NewReader(root string, turn *sync.Mutex) (*Reader, error) {
	program, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Errorf("the go command, which names the files of a package and builds the function to compare with, isn't there: %w; install Go, or put its folder on PATH", err)
	}
	return &Reader{root: root, goProgram: program, turn: turn, packages: map[string]*loaded{}}, nil
}

func (r *Reader) Close() error {
	if r.folder == "" {
		return nil
	}
	return os.RemoveAll(r.folder)
}

func (r *Reader) newFolder() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.folder == "" {
		folder, err := os.MkdirTemp("", "proctor-prove-")
		if err != nil {
			return "", err
		}
		r.folder = folder
	}
	return os.MkdirTemp(r.folder, "package-")
}

func refuse(format string, args ...any) error {
	return &proof.Refusal{Rule: proof.RuleFunction, Message: fmt.Sprintf(format, args...)}
}

func (r *Reader) Function(ctx context.Context, name string) (proof.Function, error) {
	folder, function, ok := strings.CutLast(name, ".")
	if !ok || !token.IsIdentifier(function) || function == "_" {
		return proof.Function{}, refuse("%q doesn't name a function; %s", name, functionForm)
	}
	folder, function = r.owner(folder, function)
	l := r.lock(folder)
	defer l.Unlock()
	src, err := r.load(ctx, folder, l)
	if err != nil {
		return proof.Function{}, err
	}
	decl, err := src.find(function)
	if err != nil {
		return proof.Function{}, err
	}
	var f translation
	if short := src.translating(ctx, r, func() { f, err = src.translate(decl) }); short != nil {
		return proof.Function{}, short
	}
	return f.Function, err
}

func (r *Reader) owner(folder, function string) (string, string) {
	if owner, of, nested := strings.CutLast(folder, "."); nested && token.IsIdentifier(of) && r.checkFolder(folder) != nil && r.checkFolder(owner) == nil {
		return owner, of + "." + function
	}
	return folder, function
}

func (r *Reader) lock(folder string) *loaded {
	r.mu.Lock()
	l := r.packages[folder]
	if l == nil {
		l = &loaded{}
		r.packages[folder] = l
	}
	r.mu.Unlock()
	l.Lock()
	return l
}

func (r *Reader) load(ctx context.Context, folder string, l *loaded) (*source, error) {
	if l.source != nil || l.err != nil {
		return l.source, l.err
	}
	err := r.checkFolder(folder)
	var src *source
	if err == nil {
		src, err = r.loadPackage(ctx, folder)
	}
	if err = proof.MarkScarcity(err); lasting(ctx, err) {
		l.source, l.err = src, err
	}
	return src, err
}

func lasting(ctx context.Context, err error) bool {
	return err == nil || ctx.Err() == nil && !errors.Is(err, errTooLong) && !proof.IsScarcity(err)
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
	if decl := s.declared[name]; decl != nil {
		return decl, nil
	}
	if of, method, ok := strings.Cut(name, "."); ok {
		return nil, s.noMethod(of, method)
	}
	if o := s.types.Scope().Lookup(name); o != nil {
		return nil, refuse("%s in %s is a %s, not a function; %s", name, s.shown(), kind(o), functionForm)
	}
	for _, key := range slices.Sorted(maps.Keys(s.declared)) {
		if strings.HasSuffix(key, "."+name) {
			return nil, refuse("%s in %s is a method; name it with its type, as %s.%s", name, s.shown(), s.folder, key)
		}
	}
	return nil, refuse("the package in %s has no function %s on %s; %s", s.shown(), name, platform, functionForm)
}

func (s *source) noMethod(of, method string) error {
	if named, ok := s.types.Scope().Lookup(of).(*types.TypeName); ok {
		o, _, _ := types.LookupFieldOrMethod(named.Type(), true, s.types, method)
		if fn, ok := o.(*types.Func); ok && funcKey(fn) != of+"."+method {
			from := funcKey(fn)
			if fn.Pkg() != s.types {
				from = fn.Pkg().Name() + "." + from
			}
			return refuse("%s in %s has the method %s only through a type it embeds; name %s instead", of, s.shown(), method, from)
		}
		return refuse("the type %s in %s has no method %s of its own on %s; %s", of, s.shown(), method, platform, functionForm)
	}
	return refuse("the package in %s has no type %s on %s; %s", s.shown(), of, platform, functionForm)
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
	return proof.Place{File: at.Filename, Line: at.Line, Spot: at.Column}
}
