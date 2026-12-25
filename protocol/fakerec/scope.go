package fakerec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	ReceivedPath = "/__proctor/received"
	FieldSeq     = "seq"
	FieldTrunc   = "truncated"
	FieldAt      = "at"
	FieldKind    = "kind"
	FieldRoute   = "route"
)

var CommonFields = []string{FieldSeq, FieldTrunc, FieldAt, FieldKind}

type Scope struct {
	After uint64
	Where Where
	Text  *string
}

func (s Scope) Values() url.Values {
	q := url.Values{}
	if s.After > 0 {
		q.Set("after", strconv.FormatUint(s.After, 10))
	}
	if len(s.Where) > 0 {
		b, _ := json.Marshal(s.Where.JSON())
		q.Set("where", string(b))
	}
	if s.Text != nil {
		q.Set("text_contains", *s.Text)
	}
	return q
}

func ScopeFromValues(q url.Values) (Scope, error) {
	var s Scope
	for k := range q {
		switch k {
		case "after", "where", "text_contains":
		default:
			return Scope{}, fmt.Errorf("unknown parameter %q; a read takes after, where and text_contains", k)
		}
		if len(q[k]) != 1 {
			return Scope{}, fmt.Errorf("%s is given %d times; give it once", k, len(q[k]))
		}
	}
	if v := q.Get("after"); v != "" {
		n, err := AfterValue(v)
		if err != nil {
			return Scope{}, err
		}
		s.After = n
	}
	if v, has := q["where"]; has {
		raw, err := DecodeJSON([]byte(v[0]))
		if err != nil {
			return Scope{}, fmt.Errorf("where isn't one JSON object: %v", err)
		}
		w, err := ParseWhere(raw)
		if err != nil {
			return Scope{}, err
		}
		s.Where = w
	}
	if v, has := q["text_contains"]; has {
		if v[0] == "" {
			return Scope{}, errors.New("text_contains is empty, so it would keep every record")
		}
		t := v[0]
		s.Text = &t
	}
	return s, nil
}

func (s Scope) Keeps(rec map[string]any) bool {
	if !s.Where.Holds(rec) {
		return false
	}
	return s.Text == nil || textHolds(rec, *s.Text)
}

func textHolds(rec map[string]any, text string) bool {
	for k, v := range rec {
		if isCommon(k) {
			continue
		}
		if strings.Contains(k, text) || holds(v, text) {
			return true
		}
	}
	return false
}

func (s Scope) Undecided(rec map[string]any, cutFields []string) bool {
	if rec[FieldTrunc] != true {
		return false
	}
	readsCut := func(m Match) bool {
		head, ok := m.Path.Head()
		return !ok || len(cutFields) == 0 || slices.Contains(cutFields, head)
	}
	for _, m := range s.Where {
		if !readsCut(m) && !m.Holds(rec) {
			return false
		}
	}
	for _, m := range s.Where {
		if readsCut(m) && (m.Op != OpContains || m.Path.FromEnd() || !m.Holds(rec)) {
			return true
		}
	}
	return s.Text != nil && !textHolds(rec, *s.Text)
}

func (s Scope) Describe() string {
	var parts []string
	if s.After > 0 {
		parts = append(parts, fmt.Sprintf("after %d", s.After))
	}
	for _, m := range s.Where {
		b, _ := json.Marshal(m.JSON())
		parts = append(parts, m.Path.src+" "+string(b))
	}
	if s.Text != nil {
		parts = append(parts, fmt.Sprintf("text_contains %q", *s.Text))
	}
	if len(parts) == 0 {
		return "every record"
	}
	return strings.Join(parts, ", ")
}

func isCommon(k string) bool {
	return slices.Contains(CommonFields, k)
}

func holds(v any, s string) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, s)
	case json.Number:
		return strings.Contains(x.String(), s)
	case map[string]any:
		for k, e := range x {
			if strings.Contains(k, s) || holds(e, s) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if holds(e, s) {
				return true
			}
		}
	}
	return false
}

func AfterValue(v any) (uint64, error) {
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
	case int:
		s = strconv.Itoa(x)
	case uint64:
		return x, nil
	default:
		return 0, fmt.Errorf("after must be a whole number, not %T", v)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("after %q must be a whole number of 0 or more, such as the last_seq a mark saved", s)
	}
	return n, nil
}

func DecodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if !AtEnd(dec) {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

func AtEnd(dec *json.Decoder) bool {
	_, err := dec.Token()
	return errors.Is(err, io.EOF)
}

func ToRecord(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	d, err := DecodeJSON(b)
	if err != nil {
		return nil, err
	}
	m, ok := d.(map[string]any)
	if !ok {
		return nil, errors.New("a record must be a JSON object")
	}
	return m, nil
}
