package postgres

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
		case strings.HasPrefix(q[i:], "--"):
			end := strings.IndexAny(q[i:], "\r\n")
			if end < 0 {
				return out, nil
			}
			i += end + 1
		case strings.HasPrefix(q[i:], "/*"):
			depth, j := 1, i+2
			for j < len(q) && depth > 0 {
				switch {
				case strings.HasPrefix(q[j:], "/*"):
					depth++
					j += 2
				case strings.HasPrefix(q[j:], "*/"):
					depth--
					j += 2
				default:
					j++
				}
			}
			if depth > 0 {
				return nil, errors.New("the query holds a comment that never ends; close it")
			}
			i = j
		case c == '\'':
			escapes := i > 0 && (q[i-1] == 'E' || q[i-1] == 'e') && (len(out) > 0 && out[len(out)-1].word && strings.EqualFold(out[len(out)-1].text, "E"))
			j, ok := closeQuote(q, i, '\'', escapes)
			if !ok {
				return nil, errors.New("the query holds a string that never ends; close it with a single quote")
			}
			out = append(out, token{text: "'"})
			i = j + 1
		case c == '"':
			j, ok := closeQuote(q, i, '"', false)
			if !ok {
				return nil, errors.New("the query holds a quoted name that never ends; close it with a double quote")
			}
			out = append(out, token{text: strings.ReplaceAll(q[i+1:j], `""`, `"`), quoted: true})
			i = j + 1
		case c == '$' && dollarTag(q[i:]) != "":
			tag := dollarTag(q[i:])
			end := strings.Index(q[i+len(tag):], tag)
			if end < 0 {
				return nil, errors.New("the query holds a dollar-quoted string that never ends; close it with the same $tag$ it opened with")
			}
			out = append(out, token{text: "'"})
			i += len(tag) + end + len(tag)
		case wordByte(c):
			j := i
			for j < len(q) && (wordByte(q[j]) || q[j] == '$') {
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

func dollarTag(s string) string {
	for j := 1; j < len(s); j++ {
		switch {
		case s[j] == '$':
			return s[:j+1]
		case !wordByte(s[j]) || (j == 1 && s[j] >= '0' && s[j] <= '9'):
			return ""
		}
	}
	return ""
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
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

var readStarts = map[string]bool{"SELECT": true, "WITH": true, "TABLE": true, "VALUES": true}

var writeWords = map[string]string{
	"INSERT": "which writes",
	"UPDATE": "which writes, or locks the rows it reads as FOR UPDATE or FOR NO KEY UPDATE",
	"DELETE": "which writes",
	"MERGE":  "which writes",
	"INTO":   "which creates a table from what the query reads",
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
		if why, ok := writeWords[upper]; ok {
			hint := ""
			if upper != "INTO" {
				hint = fmt.Sprintf(", and a column of that name is written in double quotes, as \"%s\"", strings.ToLower(t.text))
			}
			return fmt.Sprintf("the query holds %s, %s; a database check only reads%s", upper, why, hint)
		}
		if (upper == "FOR" || upper == "KEY") && i+1 < len(toks) && toks[i+1].word && strings.EqualFold(toks[i+1].text, "SHARE") {
			return "the query holds FOR SHARE or FOR KEY SHARE, which locks the rows it reads; a database check only reads"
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
			switch {
			case t.word && !strings.EqualFold(t.text, name), t.quoted && t.text != name, !t.word && !t.quoted:
				continue
			case i > 0 && toks[i-1].word && strings.EqualFold(toks[i-1].text, "AS"):
				continue
			case i+1 < len(toks) && toks[i+1].text == "(":
				continue
			case qual != "" && i > 1 && toks[i-1].text == "." && !strings.EqualFold(toks[i-2].text, qual):
				continue
			}
			out = append(out, o)
			break
		}
	}
	sort.Strings(out)
	return out
}
