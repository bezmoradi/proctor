package golang

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const turnsPlace leafKind = "turns"

type place struct {
	path  []int
	kind  leafKind
	group int
	into  int
}

type insertion struct {
	from, to int
	text     string
}

func (p place) String() string {
	steps := make([]string, len(p.path))
	for i, step := range p.path {
		steps[i] = strconv.Itoa(step)
	}
	return fmt.Sprintf("%s/%s/%d/%d", strings.Join(steps, "."), p.kind, p.group, p.into)
}

func written(places []place) string {
	out := make([]string, len(places))
	for i, p := range places {
		out[i] = p.String()
	}
	return strings.Join(out, " ")
}

func (s *source) unusedMark() string {
	mark := "proctor"
	for _, f := range s.syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			if name, ok := n.(*ast.Ident); ok {
				for strings.Contains(name.Name, mark) {
					mark += "x"
				}
			}
			return true
		})
	}
	return mark
}

func (s *source) copies(functions []string, mark string) map[string]string {
	byFile := map[string][]string{}
	for i, name := range functions {
		f := s.translated[name]
		if !f.copied() {
			continue
		}
		for _, decl := range f.copiedDecls() {
			file := s.files.PositionFor(decl.Pos(), false).Filename
			byFile[file] = append(byFile[file], s.copyOf(f, decl, copyPrefix(mark, i), mark))
		}
	}
	out := map[string]string{}
	for _, file := range slices.Sorted(maps.Keys(byFile)) {
		out[filepath.Join(s.listed.Dir, filepath.Base(file))] = string(s.texts[file]) + "\n\n" + strings.Join(byFile[file], "\n\n") + "\n"
	}
	return out
}

func (f translation) copied() bool { return len(f.loops)+len(f.watching.sites) > 0 }

func (f translation) copiedDecls() []*ast.FuncDecl {
	decls := map[*ast.FuncDecl]bool{f.decl: true}
	for _, decl := range f.watching.calls {
		decls[decl] = true
	}
	return slices.SortedFunc(maps.Keys(decls), func(a, b *ast.FuncDecl) int { return cmp.Compare(a.Pos(), b.Pos()) })
}

func (s *source) copyOf(f translation, decl *ast.FuncDecl, prefix, mark string) string {
	at := func(p token.Pos) int { return s.files.PositionFor(p, false).Offset }
	from := at(decl.Type.Func)
	opened, closed := f.watching.edits(decl, mark, at)
	edits := closed
	if decl == f.decl {
		for _, l := range f.loops {
			edits = append(edits, l.edits(mark, at)...)
		}
	}
	edits = append(append(edits, opened...), insertion{at(decl.Name.Pos()), at(decl.Name.End()), prefix + decl.Name.Name})
	for name, called := range f.watching.calls {
		if decl.Pos() <= name.Pos() && name.End() <= decl.End() {
			edits = append(edits, insertion{at(name.Pos()), at(name.End()), prefix + called.Name.Name})
		}
	}
	slices.SortStableFunc(edits, func(a, b insertion) int { return cmp.Compare(a.from, b.from) })
	text := s.texts[s.files.PositionFor(decl.Pos(), false).Filename]
	var out strings.Builder
	for _, e := range edits {
		out.Write(text[from:e.from])
		out.WriteString(e.text)
		from = e.to
	}
	out.Write(text[from:at(decl.End())])
	return out.String()
}

func copyPrefix(mark string, function int) string { return fmt.Sprintf("%sCopy%dOf", mark, function) }

func (l loopCopy) edits(mark string, at func(token.Pos) int) []insertion {
	count := fmt.Sprintf("%sTurns%d", mark, l.Number)
	before, report := count+" := 0; ", fmt.Sprintf("%sTurn(%d, %s", mark, l.Number, count)
	for _, o := range l.seen {
		report += ", &" + o.Name()
	}
	report += "); " + count + "++; "
	var out []insertion
	var body *ast.BlockStmt
	switch s := l.stmt.(type) {
	case *ast.ForStmt:
		body = s.Body
	case *ast.RangeStmt:
		body = s.Body
		var set, held []string
		for i, e := range []ast.Expr{s.Key, s.Value} {
			if e == nil || isBlank(e) {
				continue
			}
			name := fmt.Sprintf("%sItem%d%c", mark, l.Number, 'a'+i)
			set, held = append(set, e.(*ast.Ident).Name), append(held, name)
			out = append(out, insertion{at(e.Pos()), at(e.End()), name})
		}
		if len(set) > 0 {
			if s.Tok == token.ASSIGN {
				before += strings.Join(held, ", ") + " := " + strings.Join(set, ", ") + "; "
			}
			report += strings.Join(set, ", ") + " " + s.Tok.String() + " " + strings.Join(held, ", ") + "; "
		}
	}
	start, open, end := at(l.stmt.Pos()), at(body.Lbrace)+1, at(l.stmt.End())
	return append(out, insertion{start, start, "{ " + before}, insertion{open, open, " " + report}, insertion{end, end, " }"})
}
