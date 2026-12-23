package stepcheck

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	rowCountPath   = "$.row_count"
	firstRowPrefix = "$.rows[0]."
)

var (
	valueName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretName = regexp.MustCompile(`^secret\.[A-Za-z_][A-Za-z0-9_]*$`)
)

func Matchers(expect any) int {
	m, _ := expect.(map[string]any)
	n := 0
	for _, v := range m {
		switch t := v.(type) {
		case map[string]any:
			n += len(t)
		case []any:
			n += len(t)
		}
	}
	return n
}

func QueryText(driver, text, place, path string) []protocol.Problem {
	var out []protocol.Problem
	refuse := func(format string, args ...any) {
		out = append(out, protocol.Problem{Rule: "HTTP-02", Message: fmt.Sprintf(format, args...), Path: path})
	}
	names, err := refs.Names(text)
	if err != nil {
		refuse("%v", err)
		return out
	}
	for _, n := range names {
		switch {
		case secretName.MatchString(n):
			refuse(refs.SecretRefusal(driver), n, place)
		case refs.IsFill(n):
			refuse(refs.FillRefusal, n, place)
		case !valueName.MatchString(n) && !refs.Computed(n):
			refuse("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", n)
		}
	}
	return out
}

func Rows(expect any, save map[string]string) []protocol.Problem {
	var out []protocol.Problem
	refuse := func(rule, path, format string, args ...any) {
		out = append(out, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
	}
	if Matchers(expect) == 0 {
		refuse("EXE-03", "$.expect", "a database check needs at least one expectation")
	}
	if len(save) > 0 && !oneRow(expect) {
		refuse("EXE-02", "$.save", "a database check can save values only when it expects exactly one row (expect.equal[%q]: 1)", rowCountPath)
	}
	for _, name := range slices.Sorted(maps.Keys(save)) {
		if !firstRowColumn(save[name]) {
			refuse("EXE-02", "$.save", "save %s: %q must name a column of the only row, as %s<column> or %s['<column>']", name, save[name], firstRowPrefix, strings.TrimSuffix(firstRowPrefix, "."))
		}
	}
	return out
}

func oneRow(expect any) bool {
	m, _ := expect.(map[string]any)
	equal, _ := m["equal"].(map[string]any)
	n, ok := equal[rowCountPath].(json.Number)
	if !ok {
		return false
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	return err == nil && i == 1
}

func firstRowColumn(path string) bool {
	segs, err := jsonpath.Parse(path)
	return err == nil && len(segs) >= 3 && jsonpath.String(segs[:2])+"." == firstRowPrefix && !segs[2].IsIndex
}
