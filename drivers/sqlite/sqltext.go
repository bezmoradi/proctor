package sqlite

import (
	"sort"
	"strings"
)

type token struct {
	text   string
	word   bool
	quoted bool
}

func lex(q string) []token {
	var out []token
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case strings.HasPrefix(q[i:], "--"):
			end := strings.IndexByte(q[i:], '\n')
			if end < 0 {
				return out
			}
			i += end + 1
		case strings.HasPrefix(q[i:], "/*"):
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case c == '\'' || c == '"' || c == '`' || c == '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			j := i + 1
			for ; j < len(q); j++ {
				if q[j] == closer {
					if closer != ']' && j+1 < len(q) && q[j+1] == closer {
						j++
						continue
					}
					break
				}
			}
			if j >= len(q) {
				return out
			}
			if c == '\'' {
				out = append(out, token{text: "'"})
			} else {
				text := q[i+1 : j]
				if closer != ']' {
					text = strings.ReplaceAll(text, string(closer)+string(closer), string(closer))
				}
				out = append(out, token{text: text, quoted: true})
			}
			i = j + 1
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
	return out
}

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func namedObjects(q string, objects []string) []string {
	toks := lex(q)
	var out []string
	for _, o := range objects {
		for i, t := range toks {
			switch {
			case !(t.word || t.quoted) || !strings.EqualFold(t.text, o):
				continue
			case i > 0 && toks[i-1].word && strings.EqualFold(toks[i-1].text, "AS"):
				continue
			case i+1 < len(toks) && toks[i+1].text == "(":
				continue
			case i > 1 && toks[i-1].text == "." && !strings.EqualFold(toks[i-2].text, "main"):
				continue
			}
			out = append(out, o)
			break
		}
	}
	sort.Strings(out)
	return out
}

func cteCandidates(q string) []string {
	toks := lex(q)
	isAS := func(i int) bool { return i < len(toks) && toks[i].word && strings.EqualFold(toks[i].text, "AS") }
	seen := map[string]bool{}
	var out []string
	for i, t := range toks {
		if !(t.word || t.quoted) {
			continue
		}
		j := i + 1
		if j < len(toks) && toks[j].text == "(" {
			j++
			for j < len(toks) && (toks[j].word || toks[j].quoted || toks[j].text == ",") {
				j++
			}
			if j >= len(toks) || toks[j].text != ")" {
				continue
			}
			j++
		}
		if !isAS(j) {
			continue
		}
		name := strings.ToLower(t.text)
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}
