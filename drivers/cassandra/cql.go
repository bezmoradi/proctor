package cassandra

import (
	"errors"
	"fmt"
	"strings"
)

type tokenKind int

const (
	tokWord tokenKind = iota
	tokQuoted
	tokString
	tokPunct
	tokMarker
)

type token struct {
	kind tokenKind
	text string
}

type selectStmt struct {
	keyspace string
	table    string
	markers  int
}

func isLetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isWordByte(b byte) bool {
	return isLetter(b) || b >= '0' && b <= '9' || b == '_'
}

func lex(q string) ([]token, error) {
	var out []token
	for i := 0; i < len(q); {
		b := q[i]
		switch {
		case b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f':
			i++
		case strings.HasPrefix(q[i:], "--") || strings.HasPrefix(q[i:], "//"):
			end := strings.IndexAny(q[i:], "\r\n")
			if end < 0 {
				return nil, errors.New("the query has a -- or // comment that doesn't end with a line break, which CQL requires")
			}
			i += end + 1
		case strings.HasPrefix(q[i:], "/*"):
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				return nil, errors.New("the query has a /* comment that never ends; close it with */")
			}
			i += 2 + end + 2
		case strings.HasPrefix(q[i:], "$$"):
			end := strings.Index(q[i+2:], "$$")
			if end < 0 {
				return nil, errors.New("the query has a $$ string that never ends; close it with $$")
			}
			out = append(out, token{tokString, q[i+2 : i+2+end]})
			i += 2 + end + 2
		case b == '\'' || b == '"':
			var sb strings.Builder
			j := i + 1
			closed := false
			for j < len(q) {
				if q[j] == b {
					if j+1 < len(q) && q[j+1] == b {
						sb.WriteByte(b)
						j += 2
						continue
					}
					closed = true
					j++
					break
				}
				sb.WriteByte(q[j])
				j++
			}
			if !closed {
				if b == '"' {
					return nil, errors.New("the query has a quoted name that never ends; close it with a double quote")
				}
				return nil, errors.New("the query has a string that never ends; close it with a single quote")
			}
			kind := tokString
			if b == '"' {
				kind = tokQuoted
			}
			out = append(out, token{kind, sb.String()})
			i = j
		case isWordByte(b):
			j := i
			for j < len(q) && isWordByte(q[j]) {
				j++
			}
			out = append(out, token{tokWord, strings.ToLower(q[i:j])})
			i = j
		case b == '?':
			out = append(out, token{tokMarker, "?"})
			i++
		default:
			out = append(out, token{tokPunct, string(b)})
			i++
		}
	}
	return out, nil
}

func parseSelect(q string) (selectStmt, error) {
	var s selectStmt
	toks, err := lex(q)
	if err != nil {
		return s, err
	}
	if n := len(toks); n > 0 && toks[n-1].kind == tokPunct && toks[n-1].text == ";" {
		toks = toks[:n-1]
	}
	if len(toks) == 0 {
		return s, errors.New("the query holds no statement; write one SELECT")
	}
	for _, t := range toks {
		if t.kind == tokPunct && t.text == ";" {
			return s, errors.New("the query holds more than one statement; the cassandra driver sends one SELECT")
		}
	}
	first := toks[0]
	if first.kind != tokWord || first.text != "select" {
		what := "doesn't start with a statement keyword"
		if first.kind == tokWord && isLetter(first.text[0]) {
			word := strings.ToUpper(first.text)
			if word == "BEGIN" {
				word = "BATCH"
			}
			what = "is a " + word + " statement"
			if strings.ContainsRune("AEIOU", rune(word[0])) {
				what = "is an " + word + " statement"
			}
		}
		return s, fmt.Errorf("the query %s; the cassandra driver sends only SELECT, so a check can't change what it reads", what)
	}
	depth := 0
	from := -1
	for i, t := range toks[1:] {
		switch {
		case t.kind == tokPunct && strings.ContainsAny(t.text, "([{"):
			depth++
		case t.kind == tokPunct && strings.ContainsAny(t.text, ")]}"):
			depth--
		case t.kind == tokWord && t.text == "from" && depth == 0:
			from = i + 1
		}
		if from >= 0 {
			break
		}
	}
	if from < 0 {
		return s, errors.New("the query has no FROM <table>; the cassandra driver sends a SELECT from one declared table")
	}
	name := func(i int) (string, bool) {
		if i >= len(toks) {
			return "", false
		}
		t := toks[i]
		if t.kind == tokQuoted || t.kind == tokWord && isLetter(t.text[0]) {
			return t.text, true
		}
		return "", false
	}
	first1, ok := name(from + 1)
	if !ok {
		return s, errors.New("the query's FROM isn't followed by a table name; name a declared table after FROM")
	}
	next := from + 2
	if next < len(toks) && toks[next].kind == tokPunct && toks[next].text == "." {
		second, ok := name(next + 1)
		if !ok {
			return s, fmt.Errorf("the query's FROM %s. isn't followed by a table name; name a declared table after it", first1)
		}
		s.keyspace, s.table = first1, second
	} else {
		s.table = first1
	}
	for _, t := range toks {
		if t.kind == tokMarker {
			s.markers++
		}
	}
	return s, nil
}
