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
	return fmt.Sprintf("%s/%s/%d", strings.Join(steps, "."), p.kind, p.group)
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
	for _, name := range functions {
		if f := s.translated[name]; len(f.loops) > 0 {
			file := s.files.PositionFor(f.decl.Pos(), false).Filename
			byFile[file] = append(byFile[file], s.copyOf(f, mark))
		}
	}
	out := map[string]string{}
	for _, file := range slices.Sorted(maps.Keys(byFile)) {
		out[filepath.Join(s.listed.Dir, filepath.Base(file))] = string(s.texts[file]) + "\n\n" + strings.Join(byFile[file], "\n\n") + "\n"
	}
	return out
}

func (s *source) copyOf(f translation, mark string) string {
	at := func(p token.Pos) int { return s.files.PositionFor(p, false).Offset }
	from := at(f.decl.Type.Func)
	edits := []insertion{{at(f.decl.Name.Pos()), at(f.decl.Name.End()), copyName(f.decl, mark)}}
	for _, l := range f.loops {
		edits = append(edits, l.edits(mark, at)...)
	}
	slices.SortStableFunc(edits, func(a, b insertion) int { return cmp.Compare(a.from, b.from) })
	text := s.texts[s.files.PositionFor(f.decl.Pos(), false).Filename]
	var out strings.Builder
	for _, e := range edits {
		out.Write(text[from:e.from])
		out.WriteString(e.text)
		from = e.to
	}
	out.Write(text[from:at(f.decl.End())])
	return out.String()
}

func copyName(decl *ast.FuncDecl, mark string) string { return mark + "Copy" + decl.Name.Name }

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
