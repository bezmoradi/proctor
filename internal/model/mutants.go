package model

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
)

type Mutation struct {
	Mutants string `yaml:"mutants" json:"mutants"`
}

type Mutant struct {
	ID       string   `yaml:"id" json:"id"`
	Title    string   `yaml:"title" json:"title"`
	Edits    []Edit   `yaml:"edits" json:"edits"`
	KilledBy []string `yaml:"killed_by" json:"killed_by,omitempty"`
}

type Edit struct {
	File    string `yaml:"file" json:"file"`
	Find    string `yaml:"find" json:"find"`
	Replace string `yaml:"replace" json:"replace" strictyaml:"empty_when_left_out"`
	Count   *int   `yaml:"count" json:"count,omitempty"`
	Line    *int   `yaml:"line" json:"line,omitempty"`
}

func (e Edit) Times() int {
	if e.Count == nil {
		return 1
	}
	return *e.Count
}

const BaselineID = "baseline"

type Span struct {
	Edit       int
	Start, End int
}

type EditError struct {
	Where   string
	Problem string
	Fix     string
}

func (e *EditError) Error() string {
	if e.Where == "" {
		return e.Problem + "; " + e.Fix
	}
	return e.Where + ": " + e.Problem + "; " + e.Fix
}

func WithoutFix(err error) string {
	if e, ok := errors.AsType[*EditError](err); ok {
		return strings.TrimSuffix(err.Error(), "; "+e.Fix)
	}
	return err.Error()
}

func LocateAtLine(text, find string, line int) (int, error) {
	start, end, lines := lineBounds(text, line)
	if start < 0 {
		return 0, &EditError{Problem: fmt.Sprintf("the edit didn't apply: find not at line %d (the file has %s)", line, plural.Count(lines, "line")), Fix: "update line to where find is now"}
	}
	var at []int
	for i := start; i < end; i++ {
		if strings.HasPrefix(text[i:], find) {
			at = append(at, i)
		}
	}
	switch len(at) {
	case 0:
		return 0, &EditError{Problem: fmt.Sprintf("the edit didn't apply: find not at line %d", line), Fix: "update line to where find is now"}
	case 1:
		return at[0], nil
	}
	return 0, &EditError{Problem: fmt.Sprintf("the edit didn't apply: find starts %d times on line %d", len(at), line), Fix: "make find longer so one match starts there"}
}

func lineBounds(text string, line int) (start, end, lines int) {
	lines = strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	if line < 1 || line > lines {
		return -1, -1, lines
	}
	start = 0
	for n := 1; n < line; n++ {
		start += strings.IndexByte(text[start:], '\n') + 1
	}
	end = len(text)
	if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i + 1
	}
	return start, end, lines
}

func ApplyEdits(text string, edits []Edit, index []int) (string, error) {
	var spans []Span
	for k, e := range edits {
		if e.Line != nil {
			at, err := LocateAtLine(text, e.Find, *e.Line)
			if err != nil {
				return "", fmt.Errorf("edits[%d]: %w", index[k], err)
			}
			spans = append(spans, Span{Edit: k, Start: at, End: at + len(e.Find)})
			continue
		}
		var found []Span
		for from := 0; ; {
			i := strings.Index(text[from:], e.Find)
			if i < 0 {
				break
			}
			found = append(found, Span{Edit: k, Start: from + i, End: from + i + len(e.Find)})
			from += i + len(e.Find)
		}
		if len(found) != e.Times() {
			return "", &EditError{Where: fmt.Sprintf("edits[%d]", index[k]), Problem: fmt.Sprintf("the edit didn't apply: found %s, expected %d", plural.Count(len(found), "time"), e.Times()), Fix: "update find or count to the file as it is now"}
		}
		spans = append(spans, found...)
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	for i := 1; i < len(spans); i++ {
		if spans[i].Start < spans[i-1].End {
			a, b := index[spans[i-1].Edit], index[spans[i].Edit]
			if a == b {
				return "", &EditError{Where: fmt.Sprintf("edits[%d]", a), Problem: "the edit didn't apply: its matches overlap", Fix: "make find longer, or give line"}
			}
			if a > b {
				a, b = b, a
			}
			return "", &EditError{Where: fmt.Sprintf("edits[%d] and edits[%d]", a, b), Problem: "the edits didn't apply: they change overlapping text of the original file", Fix: "merge them into one edit"}
		}
	}
	var out strings.Builder
	last := 0
	for _, s := range spans {
		out.WriteString(text[last:s.Start])
		out.WriteString(edits[s.Edit].Replace)
		last = s.End
	}
	out.WriteString(text[last:])
	return out.String(), nil
}
