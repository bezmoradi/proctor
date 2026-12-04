package refs

import (
	"fmt"
	"sort"
	"strings"
)

type Token struct {
	Raw  string
	Text string
	Name string
	Ref  bool
}

func Scan(s string) ([]Token, error) {
	var out []Token
	var lit strings.Builder
	var err error
	start := 0
	flush := func(end int) {
		if end > start {
			out = append(out, Token{Raw: s[start:end], Text: lit.String()})
		}
		lit.Reset()
	}
	for i := 0; i < len(s); {
		if s[i] != '$' {
			lit.WriteByte(s[i])
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '$' {
			j++
		}
		if j == len(s) || s[j] != '{' {
			lit.WriteString(s[i:j])
			i = j
			continue
		}
		lit.WriteString(strings.Repeat("$", (j-i)/2))
		if (j-i)%2 == 0 {
			lit.WriteByte('{')
			i = j + 1
			continue
		}
		end := strings.IndexByte(s[j+1:], '}')
		if end < 0 || strings.Contains(s[j+1:j+1+end], "${") {
			if err == nil {
				err = fmt.Errorf("unclosed ${ in %q: end the reference with }, or write $${ for a literal ${", s)
			}
			lit.WriteString("${")
			i = j + 1
			continue
		}
		flush(j - 1)
		i = j + 2 + end
		out = append(out, Token{Raw: s[j-1 : i], Name: s[j+1 : j+1+end], Ref: true})
		start = i
	}
	flush(len(s))
	return out, err
}

func Names(s string) ([]string, error) {
	toks, err := Scan(s)
	var names []string
	for _, t := range toks {
		if t.Ref {
			names = append(names, t.Name)
		}
	}
	return names, err
}

func NamesIn(v any) []string {
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			names, _ := Names(x)
			for _, n := range names {
				seen[n] = true
			}
		case map[string]any:
			for k, e := range x {
				walk(k)
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func Has(s string) bool {
	names, err := Names(s)
	return err != nil || len(names) > 0
}

func HasEscape(s string) bool {
	toks, _ := Scan(s)
	for _, t := range toks {
		if !t.Ref && t.Raw != t.Text {
			return true
		}
	}
	return false
}

func Whole(s string) (string, bool) {
	toks, err := Scan(s)
	if err != nil || len(toks) != 1 || !toks[0].Ref {
		return "", false
	}
	return toks[0].Name, true
}

func Replace(s string, f func(name string) (string, bool)) string {
	toks, _ := Scan(s)
	var b strings.Builder
	for _, t := range toks {
		if t.Ref {
			if v, ok := f(t.Name); ok {
				b.WriteString(v)
				continue
			}
		}
		b.WriteString(t.Raw)
	}
	return b.String()
}

func Mask(s, with string) string {
	return Replace(s, func(string) (string, bool) { return with, true })
}

func Template(s, with string) string {
	return Resolve(s, func(string) (string, bool) { return with, true })
}

func Literal(s string) string {
	return Resolve(s, func(string) (string, bool) { return "", false })
}

func Resolve(s string, f func(name string) (string, bool)) string {
	toks, _ := Scan(s)
	var b strings.Builder
	for _, t := range toks {
		if !t.Ref {
			b.WriteString(t.Text)
			continue
		}
		if v, ok := f(t.Name); ok {
			b.WriteString(v)
			continue
		}
		b.WriteString(t.Raw)
	}
	return b.String()
}

func Computed(name string) bool {
	return strings.HasPrefix(name, "time.") || strings.HasPrefix(name, "hmac.") || IsUUID(name)
}

const (
	RunID      = "run.id"
	UUIDPrefix = "uuid."
)

func IsUUID(name string) bool {
	label, ok := strings.CutPrefix(name, UUIDPrefix)
	if !ok || label == "" {
		return false
	}
	for i, c := range label {
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func RunScoped(name string) bool { return name == RunID || IsUUID(name) }
