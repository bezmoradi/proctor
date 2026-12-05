package fakerec

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxQuotedBytes = 256
	PathSyntax     = "$, .name, ['name'], [index], [-index], [*] for every element of a list and the filter [?@.name=='value']"
	pathFilterText = "a filter is [?@.name=='value']: @ for the element, the path of one of its values, == and a quoted text, a number, true, false or null"
)

var pathNumberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?`)

type pathStep struct {
	name    string
	index   int
	isIndex bool
	all     bool
	filter  *pathFilter
}

type pathFilter struct {
	path    []pathStep
	value   any
	literal string
}

type Path struct {
	src   string
	steps []pathStep
}

func ParsePath(s string) (Path, error) {
	if !strings.HasPrefix(s, "$") {
		return Path{}, fmt.Errorf("%q must start with $, such as $.messages[-1].role", s)
	}
	steps, rest, err := pathSteps(s, s[1:], true)
	if err != nil {
		return Path{}, err
	}
	if rest != "" {
		return Path{}, fmt.Errorf("%q: unsupported syntax at %q (supported: %s)", s, rest, PathSyntax)
	}
	return Path{src: s, steps: steps}, nil
}

func (p Path) String() string { return p.src }

func (p Path) Head() (string, bool) {
	if len(p.steps) == 0 || p.steps[0].isIndex || p.steps[0].all || p.steps[0].filter != nil {
		return "", false
	}
	return p.steps[0].name, true
}

func (p Path) Plain() bool {
	for _, st := range p.steps {
		if st.isIndex || st.all || st.filter != nil {
			return false
		}
	}
	return true
}

func (p Path) Select(doc any) []any {
	return selectPath(doc, p.steps)
}

func pathSteps(s, rest string, top bool) ([]pathStep, string, error) {
	var out []pathStep
	for rest != "" {
		switch rest[0] {
		case '.':
			n := plainNameLen(rest[1:])
			if n == 0 {
				return nil, "", fmt.Errorf("%q: expected a field name after '.' (a letter or _, then letters, digits, _ or -); write a name with other characters in brackets, as ['content-type']", s)
			}
			out = append(out, pathStep{name: rest[1 : 1+n]})
			rest = rest[1+n:]
		case '[':
			switch {
			case len(rest) > 1 && (rest[1] == '\'' || rest[1] == '"'):
				name, n, err := quotedText(rest[1:], false)
				if err != nil {
					return nil, "", fmt.Errorf("%q: %v", s, err)
				}
				rest = rest[1+n:]
				if !strings.HasPrefix(rest, "]") {
					return nil, "", fmt.Errorf("%q: expected ] after the quoted name %q", s, name)
				}
				out = append(out, pathStep{name: name})
				rest = rest[1:]
				continue
			case strings.HasPrefix(rest, "[*]"):
				if !top {
					return nil, "", fmt.Errorf("%q: the path in a filter can't hold [*]; %s", s, pathFilterText)
				}
				out = append(out, pathStep{all: true})
				rest = rest[3:]
				continue
			case strings.HasPrefix(rest, "[?"):
				if !top {
					return nil, "", fmt.Errorf("%q: the path in a filter can't hold another filter; %s", s, pathFilterText)
				}
				f, n, err := pathFilterAt(s, rest[2:])
				if err != nil {
					return nil, "", err
				}
				out = append(out, pathStep{filter: f})
				rest = rest[2+n:]
				continue
			}
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, "", fmt.Errorf("%q: unclosed '['", s)
			}
			digits := rest[1:end]
			if !wholeDigits(strings.TrimPrefix(digits, "-")) || digits == "-0" {
				return nil, "", fmt.Errorf("%q: [%s] is neither an index (a whole number, or a negative one counting from the end, as [-1] for the last element), a quoted name (['name']), [*] nor a filter ([?@.name=='value'])", s, digits)
			}
			n, err := strconv.Atoi(digits)
			if err != nil {
				return nil, "", fmt.Errorf("%q: [%s] is too large an index", s, digits)
			}
			out = append(out, pathStep{index: n, isIndex: true})
			rest = rest[end+1:]
		default:
			return out, rest, nil
		}
	}
	return out, "", nil
}

func pathFilterAt(s, rest string) (*pathFilter, int, error) {
	start := len(rest)
	bad := func(format string, args ...any) (*pathFilter, int, error) {
		return nil, 0, fmt.Errorf("%q: %s; %s", s, fmt.Sprintf(format, args...), pathFilterText)
	}
	rest = strings.TrimLeft(rest, " ")
	if !strings.HasPrefix(rest, "@") {
		return bad("the filter must start with @")
	}
	operand, after, err := pathSteps(s, rest[1:], false)
	if err != nil {
		return nil, 0, err
	}
	rest = strings.TrimLeft(after, " ")
	if !strings.HasPrefix(rest, "==") {
		return bad("the filter has no == after its path")
	}
	rest = strings.TrimLeft(rest[2:], " ")
	f := &pathFilter{path: operand}
	switch {
	case rest == "" || rest[0] == ']':
		return bad("the filter has no value after ==")
	case rest[0] == '\'' || rest[0] == '"':
		text, n, err := quotedText(rest, true)
		if err != nil {
			return nil, 0, fmt.Errorf("%q: the filter's value: %v", s, err)
		}
		f.value, f.literal = text, rest[:n]
		rest = rest[n:]
	case strings.HasPrefix(rest, "true"):
		f.value, f.literal, rest = true, "true", rest[4:]
	case strings.HasPrefix(rest, "false"):
		f.value, f.literal, rest = false, "false", rest[5:]
	case strings.HasPrefix(rest, "null"):
		f.value, f.literal, rest = nil, "null", rest[4:]
	default:
		num := pathNumberRE.FindString(rest)
		if num == "" {
			return bad("the value at %q isn't a quoted text, a number, true, false or null", rest)
		}
		f.value, f.literal = json.Number(num), num
		rest = rest[len(num):]
	}
	rest = strings.TrimLeft(rest, " ")
	switch {
	case strings.HasPrefix(rest, "&&"), strings.HasPrefix(rest, "||"):
		return bad("a filter takes one comparison, not %s", rest[:2])
	case !strings.HasPrefix(rest, "]"):
		return bad("expected ] after the value %s", f.literal)
	}
	return f, start - len(rest) + 1, nil
}

func plainNameLen(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
		if !letter && (i == 0 || c != '-' && (c < '0' || c > '9')) {
			return i
		}
	}
	return len(s)
}

func wholeDigits(s string) bool {
	if s == "" || len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func quotedText(s string, value bool) (string, int, error) {
	what := "name"
	if value {
		what = "text"
	}
	q := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == q:
			text := b.String()
			switch {
			case text == "" && !value:
				return "", 0, fmt.Errorf("a quoted name can't be empty")
			case len(text) > maxQuotedBytes:
				return "", 0, fmt.Errorf("a quoted %s can be at most %d bytes", what, maxQuotedBytes)
			case !utf8.ValidString(text):
				return "", 0, fmt.Errorf("a quoted %s must be valid UTF-8", what)
			case strings.IndexFunc(text, unicode.IsControl) >= 0:
				return "", 0, fmt.Errorf("a quoted %s can't hold control characters", what)
			}
			return text, i + 1, nil
		case c == '\\':
			if i+1 == len(s) || !strings.ContainsRune(`\'"`, rune(s[i+1])) {
				return "", 0, fmt.Errorf("a backslash in a quoted %s must be followed by \\, ' or \"", what)
			}
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, fmt.Errorf("the quoted %s has no closing %c", what, q)
}

func selectPath(doc any, steps []pathStep) []any {
	cur := []any{doc}
	for _, st := range steps {
		var next []any
		for _, v := range cur {
			switch {
			case st.all:
				if arr, ok := v.([]any); ok {
					next = append(next, arr...)
				}
			case st.filter != nil:
				arr, ok := v.([]any)
				if !ok {
					continue
				}
				for _, el := range arr {
					got := selectPath(el, st.filter.path)
					if len(got) == 1 && JSONEqual(st.filter.value, got[0]) {
						next = append(next, el)
					}
				}
			case st.isIndex:
				arr, ok := v.([]any)
				if !ok {
					continue
				}
				n := st.index
				if n < 0 {
					n += len(arr)
				}
				if n >= 0 && n < len(arr) {
					next = append(next, arr[n])
				}
			default:
				if obj, ok := v.(map[string]any); ok {
					if e, ok := obj[st.name]; ok {
						next = append(next, e)
					}
				}
			}
		}
		cur = next
		if len(cur) == 0 {
			return nil
		}
	}
	return cur
}
