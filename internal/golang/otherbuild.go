package golang

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"
)

func (t *translator) firstValue(o *types.Var) (ast.Expr, string) {
	first, why := t.src.fixed(o)
	if why != "" {
		return nil, why
	}
	if t.src.linked(o) {
		return nil, "GOFLAGS sets it with -ldflags -X"
	}
	by := t.src.others.writer(t.src, o)
	if by.why != "" {
		return nil, by.why
	}
	if other := t.src.otherBuilds(o, by.leftOut); other != "" {
		t.trusts[other] = true
	}
	return first, ""
}

func linkable(o *types.Var) bool { return types.Identical(o.Type(), types.Typ[types.String]) }

func (s *source) linked(o *types.Var) bool {
	if !linkable(o) || !strings.Contains(s.goFlags, "-X") {
		return false
	}
	paths := regexp.QuoteMeta(o.Pkg().Path())
	if o.Pkg().Name() == "main" {
		paths += "|main"
	}
	return regexp.MustCompile(`[\s='"](` + paths + `)\.` + o.Name() + `=`).MatchString(s.goFlags)
}

func (s *source) otherBuilds(o *types.Var, leftOut string) string {
	var ways []string
	if linkable(o) {
		ways = append(ways, "-ldflags -X")
	}
	if leftOut != "" {
		ways = append(ways, leftOut+", which this build leaves out")
	}
	for _, name := range s.listed.IgnoredGoFiles {
		if name != leftOut && !strings.HasSuffix(name, "_test.go") && mentions(filepath.Join(s.listed.Dir, name), o.Name()) {
			ways = append(ways, name+", which this build leaves out")
		}
	}
	if len(ways) == 0 {
		return ""
	}
	return fmt.Sprintf("%s keeps its first value in your build, not changed by %s", o.Name(), strings.Join(ways, " or by "))
}

func mentions(file, name string) bool {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return true
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && id.Name == name
		return !found
	})
	return found
}
