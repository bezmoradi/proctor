package golang

import (
	"go/types"
	"path"
	"path/filepath"
	"strings"

	"proctor/internal/proof"
)

type others struct {
	from    *source
	listed  map[string]listing
	sources map[string]*source
	writer  func(from *source, v *types.Var) writer
	short   error
}

func (s *source) inModule(importPath string) bool {
	m := s.listed.Module
	return importPath == s.listed.ImportPath || m != nil && (importPath == m.Path || strings.HasPrefix(importPath, m.Path+"/"))
}

func (s *source) owner(p *types.Package) *source {
	switch {
	case p == nil:
		return nil
	case p.Path() == s.listed.ImportPath:
		return s
	}
	return s.others.source(p.Path())
}

func (o *others) source(importPath string) *source {
	if s, done := o.sources[importPath]; done {
		return s
	}
	s, err := o.load(importPath)
	if err = proof.MarkScarcity(err); proof.IsScarcity(err) {
		o.short = err
		return nil
	}
	o.sources[importPath] = s
	return s
}

func (o *others) load(importPath string) (*source, error) {
	l, own := o.listed[importPath], o.from.listed
	if l.Module == nil || own.Module == nil || l.Module.Path != own.Module.Path || len(l.CgoFiles) > 0 {
		return nil, nil
	}
	way, err := filepath.Rel(own.Dir, l.Dir)
	if err != nil {
		return nil, nil
	}
	folder := path.Join(o.from.folder, filepath.ToSlash(way))
	if folder == ".." || strings.HasPrefix(folder, "../") {
		return nil, nil
	}
	if folder == "." {
		folder = ""
	}
	s := newSource(folder)
	s.listed, s.version, s.goFlags, s.others = l, o.from.version, o.from.goFlags, o
	if err := s.parse(); err != nil {
		return nil, err
	}
	if err := s.check(); err != nil {
		return nil, err
	}
	return s, nil
}
