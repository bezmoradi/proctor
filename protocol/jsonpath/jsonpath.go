package jsonpath

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxNameBytes = 256

type Segment struct {
	Name     string
	Index    int
	IsIndex  bool
	Wildcard bool
	Filter   *Filter
}

type Filter struct {
	Conds []Cond
}

type Cond struct {
	Path    []Segment
	Literal string
	Value   any
	Text    bool
}

type mode int

const (
	modePath mode = iota
	modeQuery
	modePattern
	modeSelector
)

func Parse(s string) ([]Segment, error) {
	return parse(s, modePath)
}

func ParseQuery(s string) ([]Segment, error) {
	return parse(s, modeQuery)
}

func ParsePattern(s string) ([]Segment, error) {
	return parse(s, modePattern)
}

func ParseSelector(s string) ([]Segment, error) {
	return parse(s, modeSelector)
}

func parse(s string, m mode) ([]Segment, error) {
	if !strings.HasPrefix(s, "$") {
		return nil, fmt.Errorf("JSONPath %q must start with $", s)
	}
	segs, rest, err := steps(s, s[1:], m)
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, fmt.Errorf("JSONPath %q: unsupported syntax at %q (supported: %s)", s, rest, supported(m))
	}
	return segs, nil
}

func supported(m mode) string {
	switch m {
	case modeQuery:
		return "$, .name, [index], [-index], ['name'] and the filter [?@.name=='value']"
	case modePattern:
		return "$, .name, [index], ['name'] and [*] for every element of a list"
	case modeSelector:
		return "$, .name, [index], [-index], ['name'], [*] for every element of a list and the filter [?@.name=='value']"
	}
	return "$, .name, [index] and ['name']"
}

func steps(s, rest string, m mode) ([]Segment, string, error) {
	query := m == modeQuery || m == modeSelector
	var segs []Segment
	for rest != "" {
		switch rest[0] {
		case '.':
			n := plainLen(rest[1:])
			if n == 0 {
				return nil, "", fmt.Errorf("JSONPath %q: expected a field name after '.' (a letter or _, then letters, digits, _ or -); write a name with other characters in brackets, as ['8080/tcp']", s)
			}
			segs = append(segs, Segment{Name: rest[1 : 1+n]})
			rest = rest[1+n:]
		case '[':
			if len(rest) > 1 && (rest[1] == '\'' || rest[1] == '"') {
				name, n, err := quoted(rest[1:], false)
				if err != nil {
					return nil, "", fmt.Errorf("JSONPath %q: %v", s, err)
				}
				rest = rest[1+n:]
				if !strings.HasPrefix(rest, "]") {
					return nil, "", fmt.Errorf("JSONPath %q: expected ] after the quoted name %q", s, name)
				}
				segs = append(segs, Segment{Name: name})
				rest = rest[1:]
				continue
			}
			if query && strings.HasPrefix(rest, "[?") {
				f, n, err := filter(s, rest[2:])
				if err != nil {
					return nil, "", err
				}
				segs = append(segs, Segment{Filter: f})
				rest = rest[2+n:]
				continue
			}
			if (m == modePattern || m == modeSelector) && strings.HasPrefix(rest, "[*]") {
				segs = append(segs, Segment{Wildcard: true})
				rest = rest[3:]
				continue
			}
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, "", fmt.Errorf("JSONPath %q: unclosed '['", s)
			}
			digits := rest[1:end]
			if query && strings.HasPrefix(digits, "-") && wholeNumber(digits[1:]) && digits != "-0" {
				n, err := strconv.Atoi(digits)
				if err != nil {
					return nil, "", fmt.Errorf("JSONPath %q: [%s] is too large an index", s, digits)
				}
				segs = append(segs, Segment{Index: n, IsIndex: true})
				rest = rest[end+1:]
				continue
			}
			n, err := strconv.Atoi(digits)
			if err != nil || !wholeNumber(digits) {
				return nil, "", fmt.Errorf("JSONPath %q: %s", s, notIndex(digits, m))
			}
			segs = append(segs, Segment{Index: n, IsIndex: true})
			rest = rest[end+1:]
		default:
			return segs, rest, nil
		}
	}
	return segs, "", nil
}

func notIndex(digits string, m mode) string {
	switch {
	case m == modePattern:
		return fmt.Sprintf("[%s] is neither an index (a non-negative whole number without a sign or leading zero), a quoted name (['name'] or [\"name\"]) nor [*] for every element of a list", digits)
	case m == modePath:
		return fmt.Sprintf("[%s] is neither an index (a non-negative whole number without a sign or leading zero) nor a quoted name (['name'] or [\"name\"])", digits)
	case m == modeSelector:
		return fmt.Sprintf("[%s] is neither an index (a whole number without a sign or leading zero, or a negative one counting from the end, as [-1] for the last element), a quoted name (['name'] or [\"name\"]), [*] for every element of a list nor a filter ([?@.name=='value'])", digits)
	case digits == "*":
		return "[*] isn't supported: to claim something of some, every or no element, use any, none or count on the list; to pick one element, use a filter, such as [?@.id=='x'], or an index, such as [0], or [-1] for the last"
	}
	return fmt.Sprintf("[%s] is neither an index (a whole number without a sign or leading zero, or a negative one counting from the end, as [-1] for the last element), a quoted name (['name'] or [\"name\"]) nor a filter ([?@.name=='value'])", digits)
}

var numberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?`)

func filter(s, rest string) (*Filter, int, error) {
	start := len(rest)
	bad := func(format string, args ...any) (*Filter, int, error) {
		return nil, 0, fmt.Errorf("JSONPath %q: %s; a filter is [?@.name=='value']: @ for the element, the path of one of its values, == and a quoted text, a number, true, false or null, with more such comparisons joined by &&", s, fmt.Sprintf(format, args...))
	}
	f := &Filter{}
	seen := map[string]bool{}
	for {
		rest = strings.TrimLeft(rest, " ")
		if !strings.HasPrefix(rest, "@") {
			if len(f.Conds) > 0 {
				return bad("each comparison after && must start with @")
			}
			return bad("the filter must start with @")
		}
		if at, eq := strings.Index(rest, "[?"), strings.Index(rest, "=="); at >= 0 && (eq < 0 || at < eq) {
			return bad("the path after @ can't hold another filter")
		}
		operand, after, err := steps(s, rest[1:], modePath)
		if err != nil {
			return nil, 0, err
		}
		rest = strings.TrimLeft(after, " ")
		if !strings.HasPrefix(rest, "==") {
			if strings.HasPrefix(rest, "]") || rest == "" || strings.HasPrefix(rest, "&&") {
				return bad("the comparison on @%s has no == and value", String(operand)[1:])
			}
			return bad("unsupported syntax at %q, where == must follow the path", rest)
		}
		rest = strings.TrimLeft(rest[2:], " ")
		c := Cond{Path: operand}
		switch {
		case rest == "" || rest[0] == ']':
			return bad("the comparison on @%s has no value after ==", String(operand)[1:])
		case rest[0] == '\'' || rest[0] == '"':
			text, n, err := quoted(rest, true)
			if err != nil {
				return nil, 0, fmt.Errorf("JSONPath %q: the filter's value: %v", s, err)
			}
			c.Value, c.Text, c.Literal = text, true, quote(text)
			rest = rest[n:]
		case strings.HasPrefix(rest, "true"), strings.HasPrefix(rest, "false"), strings.HasPrefix(rest, "null"):
			word := "null"
			switch {
			case strings.HasPrefix(rest, "true"):
				word, c.Value = "true", true
			case strings.HasPrefix(rest, "false"):
				word, c.Value = "false", false
			}
			c.Literal = word
			rest = rest[len(word):]
		default:
			num := numberRE.FindString(rest)
			if num == "" {
				return bad("the value at %q isn't a quoted text, a number, true, false or null", rest)
			}
			c.Value, c.Literal = json.Number(num), num
			rest = rest[len(num):]
		}
		key := String(operand)
		if seen[key] {
			return bad("it compares @%s twice; compare each path once", key[1:])
		}
		seen[key] = true
		f.Conds = append(f.Conds, c)
		rest = strings.TrimLeft(rest, " ")
		switch {
		case strings.HasPrefix(rest, "&&"):
			rest = rest[2:]
			continue
		case strings.HasPrefix(rest, "||"):
			return bad("a filter joins comparisons only with &&, not ||")
		case !strings.HasPrefix(rest, "]"):
			return bad("expected ] or && after the value %s", c.Literal)
		}
		break
	}
	sort.Slice(f.Conds, func(i, j int) bool { return String(f.Conds[i].Path) < String(f.Conds[j].Path) })
	return f, start - len(rest) + 1, nil
}

func ParseRelative(s string) ([]Segment, error) {
	return parse(relative(s), modePath)
}

func ParseRelativeQuery(s string) ([]Segment, error) {
	return parse(relative(s), modeQuery)
}

func relative(s string) string {
	switch {
	case strings.HasPrefix(s, "$"):
		return s
	case strings.HasPrefix(s, "["):
		return "$" + s
	}
	return "$." + s
}

func String(segs []Segment) string {
	var b strings.Builder
	b.WriteByte('$')
	for _, s := range segs {
		b.WriteString(s.text())
	}
	return b.String()
}

func Relative(segs []Segment) string {
	if len(segs) == 0 {
		return "$"
	}
	return strings.TrimPrefix(String(segs)[1:], ".")
}

func Canonical(s string) (string, error) {
	segs, err := Parse(s)
	if err != nil {
		return "", err
	}
	return String(segs), nil
}

func CanonicalQuery(s string) (string, error) {
	segs, err := ParseQuery(s)
	if err != nil {
		return "", err
	}
	return String(segs), nil
}

func Child(path, name string) string {
	return path + Segment{Name: name}.text()
}

func Plain(name string) bool {
	return name != "" && plainLen(name) == len(name)
}

func Query(segs []Segment) bool {
	for _, s := range segs {
		if s.Filter != nil || s.IsIndex && s.Index < 0 {
			return true
		}
	}
	return false
}

func (s Segment) text() string {
	switch {
	case s.Filter != nil:
		parts := make([]string, len(s.Filter.Conds))
		for i, c := range s.Filter.Conds {
			parts[i] = "@" + String(c.Path)[1:] + "==" + c.Literal
		}
		return "[?" + strings.Join(parts, " && ") + "]"
	case s.IsIndex:
		return "[" + strconv.Itoa(s.Index) + "]"
	case s.Wildcard:
		return "[*]"
	case Plain(s.Name):
		return "." + s.Name
	}
	return "[" + quote(s.Name) + "]"
}

func quote(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}

func plainLen(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
		if !letter && (i == 0 || c != '-' && (c < '0' || c > '9')) {
			return i
		}
	}
	return len(s)
}

func wholeNumber(s string) bool {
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

func quoted(s string, value bool) (string, int, error) {
	q := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == q:
			text := b.String()
			if err := checkQuoted(text, value); err != nil {
				return "", 0, err
			}
			return text, i + 1, nil
		case c == '\\':
			if i+1 == len(s) || !strings.ContainsRune(`\'"`, rune(s[i+1])) {
				return "", 0, fmt.Errorf("a backslash in a quoted %s must be followed by \\, ' or \"", what(value))
			}
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, fmt.Errorf("the quoted %s has no closing %c", what(value), q)
}

func what(value bool) string {
	if value {
		return "text"
	}
	return "name"
}

func checkQuoted(text string, value bool) error {
	w := what(value)
	switch {
	case text == "" && !value:
		return fmt.Errorf("a quoted name can't be empty")
	case len(text) > MaxNameBytes:
		return fmt.Errorf("a quoted %s can be at most %d bytes, not %d", w, MaxNameBytes, len(text))
	case !utf8.ValidString(text):
		return fmt.Errorf("a quoted %s must be valid UTF-8", w)
	case strings.IndexFunc(text, unicode.IsControl) >= 0:
		return fmt.Errorf("a quoted %s can't hold control characters", w)
	}
	return nil
}
