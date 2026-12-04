package mysql

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

const QueryRule = "DB-09"

type token struct {
	text   string
	word   bool
	quoted bool
}

func lex(q string) ([]token, error) {
	var out []token
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '#' || (c == '-' && strings.HasPrefix(q[i:], "--") && (i+2 == len(q) || q[i+2] <= ' ')):
			end := strings.IndexByte(q[i:], '\n')
			if end < 0 {
				return out, nil
			}
			i += end + 1
		case strings.HasPrefix(q[i:], "/*"):
			if strings.HasPrefix(q[i:], "/*!") || strings.HasPrefix(q[i:], "/*M!") {
				return nil, errors.New("the query holds an executable comment, /*! ... */, whose text MySQL and MariaDB run as SQL; write the SQL itself")
			}
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				return nil, errors.New("the query holds a comment that never ends; close it")
			}
			i += end + 4
		case c == '\'' || c == '"' || c == '`':
			j, ok := closeQuote(q, i, c, c != '`')
			if !ok {
				return nil, errors.New("the query holds a string or quoted name that never ends; close it with its quote")
			}
			if c == '`' {
				out = append(out, token{text: strings.ReplaceAll(q[i+1:j], "``", "`"), quoted: true})
			} else {
				out = append(out, token{text: "'"})
			}
			i = j + 1
		case wordByte(c):
			j := i
			for j < len(q) && wordByte(q[j]) {
				j++
			}
			out = append(out, token{text: q[i:j], word: true})
			i = j
		default:
			out = append(out, token{text: string(c)})
			i++
		}
	}
	return out, nil
}

func closeQuote(q string, i int, c byte, backslash bool) (int, bool) {
	for j := i + 1; j < len(q); j++ {
		switch {
		case backslash && q[j] == '\\':
			j++
		case q[j] == c && j+1 < len(q) && q[j+1] == c:
			j++
		case q[j] == c:
			return j, true
		}
	}
	return 0, false
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

var readStarts = map[string]bool{"SELECT": true, "WITH": true, "TABLE": true, "VALUES": true}

var writeWords = map[string]string{
	"INSERT":  "which writes",
	"REPLACE": "which writes",
	"UPDATE":  "which writes, or locks the rows it reads as FOR UPDATE",
	"DELETE":  "which writes",
	"INTO":    "which writes what the query reads into a variable or a file",
	"LOCK":    "which locks the rows it reads as LOCK IN SHARE MODE",
}

func queryProblem(q string) string {
	toks, err := lex(q)
	if err != nil {
		return err.Error()
	}
	first := 0
	for first < len(toks) && toks[first].text == "(" {
		first++
	}
	if first == len(toks) {
		return "the query holds no statement; write one SELECT"
	}
	if t := toks[first]; !t.word || !readStarts[strings.ToUpper(t.text)] {
		shown := "no keyword"
		if t.word {
			shown = strings.ToUpper(t.text)
		}
		return fmt.Sprintf("the query starts with %s; a database check runs one SELECT, WITH, TABLE or VALUES statement, so it can't change what it reads", shown)
	}
	for i, t := range toks {
		switch {
		case t.text == ";" && i < len(toks)-1:
			return "the query holds more than one statement; a database check runs one"
		case !t.word:
			continue
		}
		upper := strings.ToUpper(t.text)
		call := i+1 < len(toks) && toks[i+1].text == "("
		if why, ok := writeWords[upper]; ok && !(call && (upper == "INSERT" || upper == "REPLACE")) {
			return fmt.Sprintf("the query holds %s, %s; a database check only reads", upper, why)
		}
		if upper == "FOR" && i+1 < len(toks) && toks[i+1].word && strings.EqualFold(toks[i+1].text, "SHARE") {
			return "the query holds FOR SHARE, which locks the rows it reads; a database check only reads"
		}
	}
	return ""
}

func namedObjects(q string, objects []string) []string {
	toks, err := lex(q)
	if err != nil {
		return nil
	}
	var out []string
	for _, o := range objects {
		qual, name, qualified := strings.Cut(o, ".")
		if !qualified {
			name, qual = qual, ""
		}
		for i, t := range toks {
			if !(t.word || t.quoted) || !strings.EqualFold(t.text, name) {
				continue
			}
			if i > 0 && toks[i-1].word && strings.EqualFold(toks[i-1].text, "AS") {
				continue
			}
			if i+1 < len(toks) && toks[i+1].text == "(" {
				continue
			}
			if qual != "" && i > 1 && toks[i-1].text == "." && !strings.EqualFold(toks[i-2].text, qual) {
				continue
			}
			out = append(out, o)
			break
		}
	}
	sort.Strings(out)
	return out
}
