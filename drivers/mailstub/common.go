package mailstub

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	MinFor     = time.Second
	MaxFor     = time.Hour
	DefaultFor = 10 * time.Minute
	MaxTimes   = 10000
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	fillRE   = regexp.MustCompile(`^fill\([0-9]+\)$`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

var (
	str          = map[string]any{"type": "string"}
	stringList   = map[string]any{"type": "array", "items": str}
	stringLists  = map[string]any{"type": "object", "additionalProperties": stringList}
	afterSchema  = map[string]any{"type": []string{"integer", "string"}, "minimum": 0}
	seqSchema    = map[string]any{"type": "integer", "minimum": 0}
	boolSchema   = map[string]any{"type": "boolean"}
	intSchema    = map[string]any{"type": "integer"}
	nullableText = map[string]any{"type": []string{"string", "null"}}
)

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

type problems struct {
	r *protocol.ValidateResult
}

func (pr problems) add(rule, path, format string, args ...any) {
	pr.r.Problems = append(pr.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !fillRE.MatchString(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func checkRefs(pr problems, path, s string) {
	names, err := references(s)
	if err != nil {
		pr.add(rule01, path, "%v", err)
		return
	}
	for _, n := range names {
		if fillRE.MatchString(n) || secretRE.MatchString(n) {
			pr.add(rule01, path, "${%s} can't be used with the mailstub driver: the sim's mailboxes, its log and the report would hold it", n)
		}
	}
}

func literal(pr problems, path string, v any) bool {
	if s, ok := v.(string); ok && refs.Has(s) {
		pr.add(rule01, path, "%s can't be a reference; write it out", path[strings.LastIndex(path, ".")+1:])
		return false
	}
	return true
}

func walkText(pr problems, path string, v any) {
	switch x := v.(type) {
	case string:
		checkRefs(pr, path, x)
	case map[string]any:
		for _, k := range sortedKeys(x) {
			checkRefs(pr, path, k)
			walkText(pr, path+"."+k, x[k])
		}
	case []any:
		for i, e := range x {
			walkText(pr, fmt.Sprintf("%s[%d]", path, i), e)
		}
	}
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func checkUser(pr problems, path string, v string) bool {
	switch {
	case refs.Has(v):
		pr.add(rule01, path, "user takes a user name from the sim's configuration, not a reference, so the step's target is fixed")
	case !userNameRE.MatchString(v):
		pr.add(rule01, path, "user %q is not a user name (^[A-Za-z0-9][A-Za-z0-9._%%+@-]{0,127}$)", v)
	default:
		return true
	}
	return false
}

func checkAfter(pr problems, m map[string]any) {
	if v, ok := m["after"].(string); ok {
		checkRefs(pr, "$.with.after", v)
		if name, whole := refs.Whole(v); !whole || name == "run.id" {
			pr.add("EXE-01", "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
}

func checkFor(pr problems, m map[string]any) {
	v, has := m["for"]
	if !has {
		return
	}
	s, ok := v.(string)
	if !ok || !literal(pr, "$.with.for", v) {
		return
	}
	if d, err := time.ParseDuration(s); err != nil || d < MinFor || d > MaxFor {
		pr.add(rule01, "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
	}
}

func parseFor(v any) (time.Duration, error) {
	if v == nil {
		return DefaultFor, nil
	}
	s, _ := v.(string)
	d, err := time.ParseDuration(s)
	if err != nil || d < MinFor || d > MaxFor {
		return 0, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: for %q must be a duration from 1s to 1h", rule01, s)
	}
	return d, nil
}

func afterValue(v any) (uint64, error) {
	var s string
	switch x := v.(type) {
	case nil:
		return 0, nil
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return 0, fmt.Errorf("after must be a whole number, not %T", v)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("after %q must be a whole number of 0 or more, such as the last_seq a mark saved", s)
	}
	return n, nil
}

func decodeNumber(raw []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func short(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}

func overflowReasons(after, firstKept uint64, more bool, total int, cut []string, what string) []string {
	var reasons []string
	if firstKept > 0 && after < firstKept-1 {
		reasons = append(reasons, fmt.Sprintf("entries %d to %d were dropped from the sim's log, which keeps the newest 10,000 entries and 128 MiB", after+1, firstKept-1))
	}
	if more {
		reasons = append(reasons, fmt.Sprintf("%d %s are in scope, and the sim answers at most 100 (12 MiB) at once", total, what))
	}
	if len(cut) > 0 {
		reasons = append(reasons, fmt.Sprintf("the text or HTML of email %s was cut at 256 KiB (body_truncated)", strings.Join(cut, ", ")))
	}
	return reasons
}
