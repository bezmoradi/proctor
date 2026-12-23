package mutreport

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

type Hunk struct {
	Line   int
	Before []string
	After  []string
}

func locate(text string, e model.Edit) ([][2]int, error) {
	if e.Find == "" {
		return nil, errors.New("the edit's find is empty")
	}
	if e.Line != nil {
		at, err := model.LocateAtLine(text, e.Find, *e.Line)
		if err != nil {
			return nil, err
		}
		return [][2]int{{at, at + len(e.Find)}}, nil
	}
	var out [][2]int
	for from := 0; ; {
		i := strings.Index(text[from:], e.Find)
		if i < 0 {
			break
		}
		out = append(out, [2]int{from + i, from + i + len(e.Find)})
		from += i + len(e.Find)
	}
	if len(out) != e.Times() {
		return nil, fmt.Errorf("the edit didn't apply: found %s, expected %d", plural.Count(len(out), "time"), e.Times())
	}
	return out, nil
}

func hunks(text string, edits []model.Edit, index []int) ([]Hunk, error) {
	if _, err := model.ApplyEdits(text, edits, index); err != nil {
		return nil, err
	}
	var changes []change
	for k, e := range edits {
		spans, err := locate(text, e)
		if err != nil {
			return nil, fmt.Errorf("edits[%d]: %v", index[k], err)
		}
		for _, sp := range spans {
			changes = append(changes, change{start: sp[0], end: sp[1], replace: e.Replace})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].start < changes[j].start })
	var out []Hunk
	for len(changes) > 0 {
		h, n := hunkOf(text, changes)
		out = append(out, h)
		changes = changes[n:]
	}
	return out, nil
}

type change struct {
	start, end int
	replace    string
}

func hunkOf(text string, changes []change) (Hunk, int) {
	from := strings.LastIndexByte(text[:changes[0].start], '\n') + 1
	at, to := from, from
	var after strings.Builder
	n := 0
	for n < len(changes) && (n == 0 || changes[n].start < to) {
		c := changes[n]
		after.WriteString(text[at:c.start])
		after.WriteString(c.replace)
		at = c.end
		to = lineEnd(text, at, after.String())
		n++
	}
	return Hunk{
		Line:   1 + strings.Count(text[:from], "\n"),
		Before: splitLines(text[from:to]),
		After:  splitLines(after.String() + text[at:to]),
	}, n
}

func lineEnd(text string, at int, after string) int {
	if text[at-1] == '\n' && (after == "" || strings.HasSuffix(after, "\n")) {
		return at
	}
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		return at + i + 1
	}
	return len(text)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
