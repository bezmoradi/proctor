package golang

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	"proctor/internal/proof"
)

type watching struct {
	src     *source
	paused  bool
	sites   []site
	numbers map[ast.Expr]int
	calls   map[*ast.Ident]*ast.FuncDecl
	room    int
}

type site struct {
	e      ast.Expr
	decl   *ast.FuncDecl
	of     proof.Type
	asked  string
	number int
	room   bool
}

func newWatching(s *source) watching {
	return watching{src: s, numbers: map[ast.Expr]int{}, calls: map[*ast.Ident]*ast.FuncDecl{}}
}

func (t *translator) watch(e ast.Expr, v value) {
	tv := t.src.info.Types[e]
	of, plain := typeOf(tv.Type)
	if t.watching.paused || t.src != t.watching.src || tv.Value != nil || !plain || len(v.parts) != 1 {
		return
	}
	asked, ok := askedType(t.src.info, e)
	if !ok {
		return
	}
	at := t.src.place(e.Pos())
	at.Site = t.watching.number(site{e: e, decl: t.frame.decl, of: of, asked: asked})
	t.steps = append(t.steps, proof.Step{Kind: proof.StepWatch, Place: at, Values: v.parts, What: oneLine(e)})
}

func (w *watching) number(s site) int {
	number, known := w.numbers[s.e]
	if !known {
		number = len(w.sites) + 1
		w.numbers[s.e], s.number = number, number
		w.sites = append(w.sites, s)
	}
	return number
}

func (t *translator) enterRoom(e ast.Expr) {
	if !t.watching.paused && t.src == t.watching.src {
		t.watching.room = t.watching.number(site{e: e, decl: t.frame.decl, of: number, room: true})
	}
}

func (t *translator) leaveRoom(e ast.Expr, capacity proof.Expr) {
	at := t.src.place(e.Pos())
	if at.Site, t.watching.room = t.watching.room, 0; at.Site != 0 {
		t.steps = append(t.steps, proof.Step{Kind: proof.StepWatchRoom, Place: at, Values: []proof.Expr{capacity}, What: "cap(" + oneLine(e) + ")"})
	}
}

func (t *translator) watchBranch(at token.Pos, needed proof.Expr, steps []proof.Step) {
	place := t.src.place(at)
	place.Site = -int(at)
	t.steps = append(t.steps, proof.Step{Kind: proof.StepWatchBranch, Place: place, Condition: needed, Then: steps})
}

func (t *translator) unwatched(do func()) {
	paused := t.watching.paused
	t.watching.paused = true
	do()
	t.watching.paused = paused
}

func (t *translator) watchCall(c callee, e *ast.CallExpr) {
	if c.src != t.watching.src || t.src != t.watching.src {
		return
	}
	switch fun := ast.Unparen(e.Fun).(type) {
	case *ast.Ident:
		t.watching.calls[fun] = c.decl
	case *ast.SelectorExpr:
		t.watching.calls[fun.Sel] = c.decl
	}
}

func onlyWatches(steps []proof.Step) bool {
	return !slices.ContainsFunc(steps, func(s proof.Step) bool { return !s.Kind.Watches() })
}

func askedType(info *types.Info, e ast.Expr) (string, bool) {
	if b, basic := types.Unalias(info.TypeOf(e)).(*types.Basic); basic {
		return types.Default(types.Typ[b.Kind()]).(*types.Basic).Name(), true
	}
	return "", !typedByUse(info, e)
}

func typedByUse(info *types.Info, e ast.Expr) bool {
	if info.Types[e].Value != nil {
		return true
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return typedByUse(info, e.X)
	case *ast.UnaryExpr:
		return typedByUse(info, e.X)
	case *ast.BinaryExpr:
		switch e.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return true
		case token.SHL, token.SHR:
			return typedByUse(info, e.X)
		}
		return typedByUse(info, e.X) && typedByUse(info, e.Y)
	}
	return false
}

func watchFunctions(mark, harness string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func %sWatch[T %s.Any](site %s.Int, v T) T { return %s.Watch(site, v) }\n\n", mark, harness, harness, harness)
	fmt.Fprintf(&b, "func %sRoom[S ~[]T, T %s.Any](site %s.Int, v S) S { return %s.Room(site, v) }\n\n", mark, harness, harness, harness)
	for _, kind := range slices.Sorted(maps.Keys(basicTypes)) {
		if of := types.Typ[kind]; of.Info()&types.IsUntyped == 0 {
			fmt.Fprintf(&b, "type %s = %s.%s\n", watchType(mark, of.Name()), harness, exported(of.Name()))
		}
	}
	return b.String()
}

func watchType(mark, name string) string { return mark + exported(name) }

func exported(name string) string { return strings.ToUpper(name[:1]) + name[1:] }

func (s site) opening(mark string) string {
	if s.room {
		return mark + "Room(" + strconv.Itoa(s.number) + ", "
	}
	asked := ""
	if s.asked != "" {
		asked = "[" + watchType(mark, s.asked) + "]"
	}
	return mark + "Watch" + asked + "(" + strconv.Itoa(s.number) + ", "
}

func (w watching) edits(decl *ast.FuncDecl, mark string, at func(token.Pos) int) (opened, closed []insertion) {
	within := slices.DeleteFunc(slices.Clone(w.sites), func(s site) bool { return s.decl != decl })
	slices.SortStableFunc(within, func(a, b site) int { return cmp.Compare(b.e.End()-b.e.Pos(), a.e.End()-a.e.Pos()) })
	for _, s := range within {
		from, to := at(s.e.Pos()), at(s.e.End())
		opened, closed = append(opened, insertion{from, from, s.opening(mark)}), append(closed, insertion{to, to, ")"})
	}
	slices.Reverse(closed)
	return opened, closed
}

func (w *words) watched(sites []site) []proof.Watch {
	var out []proof.Watch
	for range w.count(proof.MostWatched) {
		number := w.count(len(sites))
		if number == 0 {
			w.good = false
			return nil
		}
		out = append(out, proof.Watch{Site: number, Value: w.value(proof.Variable{Type: sites[number-1].of})})
	}
	return out
}
