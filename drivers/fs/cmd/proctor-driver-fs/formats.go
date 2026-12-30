package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/onejson"
)

const maxNesting = 1000

type lineError struct {
	line int
	msg  string
}

func (e *lineError) Error() string {
	if e.line > 0 {
		return fmt.Sprintf("line %d: %s", e.line, e.msg)
	}
	return e.msg
}

func lineAt(b []byte, offset int64) int {
	if offset > int64(len(b)) {
		offset = int64(len(b))
	}
	return bytes.Count(b[:offset], []byte("\n")) + 1
}

func parseJSON(b []byte) (any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, &lineError{msg: "the file is empty"}
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := jsonValue(dec, b, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, &lineError{line: lineAt(b, dec.InputOffset()), msg: "more than one JSON value"}
	}
	if at, why := onejson.NotText(b); why != "" {
		return nil, &lineError{line: lineAt(b, int64(at)), msg: why}
	}
	return v, nil
}

func jsonLine(b []byte) (any, error) {
	v, err := parseJSON(b)
	if le, isLine := errors.AsType[*lineError](err); isLine {
		return nil, errors.New(le.msg)
	}
	return v, err
}

func jsonValue(dec *json.Decoder, b []byte, depth int) (any, error) {
	if depth > maxNesting {
		return nil, &lineError{line: lineAt(b, dec.InputOffset()), msg: fmt.Sprintf("nested deeper than %d levels", maxNesting)}
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, jsonProblem(err, dec, b)
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			at := dec.InputOffset()
			kt, err := dec.Token()
			if err != nil {
				return nil, jsonProblem(err, dec, b)
			}
			key, _ := kt.(string)
			if _, dup := obj[key]; dup {
				return nil, &lineError{line: lineAt(b, at), msg: fmt.Sprintf("duplicate key %q", key)}
			}
			v, err := jsonValue(dec, b, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, jsonProblem(err, dec, b)
		}
		return obj, nil
	case '[':
		list := []any{}
		for dec.More() {
			v, err := jsonValue(dec, b, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, jsonProblem(err, dec, b)
		}
		return list, nil
	}
	return nil, &lineError{line: lineAt(b, dec.InputOffset()), msg: fmt.Sprintf("unexpected %q", delim)}
}

func jsonProblem(err error, dec *json.Decoder, b []byte) error {
	if se, ok := errors.AsType[*json.SyntaxError](err); ok {
		return &lineError{line: lineAt(b, se.Offset), msg: se.Error()}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &lineError{line: lineAt(b, int64(len(b))), msg: "the JSON value ends too soon"}
	}
	return &lineError{line: lineAt(b, dec.InputOffset()), msg: err.Error()}
}

var (
	yamlNull  = regexp.MustCompile(`^(?:~|null|Null|NULL)?$`)
	yamlTrue  = regexp.MustCompile(`^(?:true|True|TRUE)$`)
	yamlFalse = regexp.MustCompile(`^(?:false|False|FALSE)$`)
	yamlInt   = regexp.MustCompile(`^[-+]?[0-9]+$`)
	yamlOct   = regexp.MustCompile(`^0o[0-7]+$`)
	yamlHex   = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	yamlFloat = regexp.MustCompile(`^[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)(?:[eE][-+]?[0-9]+)?$`)
	yamlInf   = regexp.MustCompile(`^(?:[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
)

const yamlRules = "the fs driver reads YAML 1.2's core schema without anchors, aliases, merge keys, explicit tags or duplicate keys, so each value means what it shows"

func parseYAML(b []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, &lineError{msg: strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, &lineError{line: extra.Line, msg: "the file holds more than one YAML document; the fs driver reads a file of one"}
	case !errors.Is(err, io.EOF):
		return nil, &lineError{msg: strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	return yamlValue(&doc, 0)
}

func yamlValue(n *yaml.Node, depth int) (any, error) {
	refuse := func(format string, args ...any) error {
		return &lineError{line: n.Line, msg: fmt.Sprintf(format, args...) + "; " + yamlRules}
	}
	switch {
	case depth > maxNesting:
		return nil, &lineError{line: n.Line, msg: fmt.Sprintf("nested deeper than %d levels", maxNesting)}
	case n.Anchor != "":
		return nil, refuse("anchor &%s", n.Anchor)
	case n.Kind == yaml.AliasNode:
		return nil, refuse("alias *%s", n.Value)
	case n.Style&yaml.TaggedStyle != 0:
		return nil, refuse("explicit tag %s", n.Tag)
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return yamlValue(n.Content[0], depth+1)
	case yaml.SequenceNode:
		list := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := yamlValue(c, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case yaml.MappingNode:
		obj := make(map[string]any, len(n.Content)/2)
		first := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			switch {
			case k.Kind != yaml.ScalarNode:
				return nil, &lineError{line: k.Line, msg: "a mapping key must be a scalar, such as text or a number"}
			case k.Anchor != "":
				return nil, &lineError{line: k.Line, msg: fmt.Sprintf("anchor &%s; %s", k.Anchor, yamlRules)}
			case k.Style&yaml.TaggedStyle != 0:
				return nil, &lineError{line: k.Line, msg: fmt.Sprintf("explicit tag %s; %s", k.Tag, yamlRules)}
			case k.Tag == "!!merge":
				return nil, &lineError{line: k.Line, msg: "merge key <<; " + yamlRules}
			}
			if line, dup := first[k.Value]; dup {
				return nil, &lineError{line: k.Line, msg: fmt.Sprintf("duplicate key %q (first at line %d); %s", k.Value, line, yamlRules)}
			}
			first[k.Value] = k.Line
			v, err := yamlValue(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			obj[k.Value] = v
		}
		return obj, nil
	case yaml.ScalarNode:
		if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return n.Value, nil
		}
		return yamlScalar(n)
	}
	return nil, &lineError{line: n.Line, msg: "a YAML node the driver doesn't know"}
}

func yamlScalar(n *yaml.Node) (any, error) {
	s := n.Value
	switch {
	case yamlNull.MatchString(s):
		return nil, nil
	case yamlTrue.MatchString(s):
		return true, nil
	case yamlFalse.MatchString(s):
		return false, nil
	case yamlInt.MatchString(s):
		return wholeNumber(s, 10)
	case yamlOct.MatchString(s):
		return wholeNumber(s[2:], 8)
	case yamlHex.MatchString(s):
		return wholeNumber(s[2:], 16)
	case yamlFloat.MatchString(s):
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, &lineError{line: n.Line, msg: fmt.Sprintf("the number %s is too large for JSON; quote it to read it as text", s)}
		}
		return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
	case yamlInf.MatchString(s):
		return nil, &lineError{line: n.Line, msg: fmt.Sprintf("%s has no JSON form; quote it to read it as text", s)}
	}
	return s, nil
}

func wholeNumber(s string, b int) (any, error) {
	v, ok := new(big.Int).SetString(s, b)
	if !ok {
		return s, nil
	}
	return json.Number(v.String()), nil
}

var (
	envKey    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envEscape = map[byte]string{'n': "\n", 't': "\t", 'r': "\r", '"': `"`, '\\': `\`, '$': "$"}
)

const dotenvRules = "the fs driver reads lines of NAME=value, optionally after export, with # comments and blank lines; a value is plain text, 'single-quoted' as written, or \"double-quoted\" with \\n, \\t, \\r, \\\", \\\\ and \\$, on one line; ${...} stays as written"

func parseDotenv(b []byte) (map[string]any, error) {
	out := map[string]any{}
	first := map[string]int{}
	for i, raw := range strings.Split(string(b), "\n") {
		line := i + 1
		s := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return nil, &lineError{line: line, msg: "no = after the name; " + dotenvRules}
		}
		key := strings.TrimSpace(s[:eq])
		if !envKey.MatchString(key) {
			return nil, &lineError{line: line, msg: fmt.Sprintf("%q isn't a variable name; %s", key, dotenvRules)}
		}
		if at, dup := first[key]; dup {
			return nil, &lineError{line: line, msg: fmt.Sprintf("%s is set again (first at line %d)", key, at)}
		}
		first[key] = line
		v, err := dotenvValue(strings.TrimLeft(s[eq+1:], " \t"))
		if err != nil {
			return nil, &lineError{line: line, msg: err.Error() + "; " + dotenvRules}
		}
		out[key] = v
	}
	return out, nil
}

func dotenvValue(s string) (string, error) {
	switch {
	case strings.HasPrefix(s, "'"):
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return "", errors.New("the single quote isn't closed on its line")
		}
		return s[1 : 1+end], trailing(s[2+end:])
	case strings.HasPrefix(s, `"`):
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			switch c := s[i]; c {
			case '"':
				return b.String(), trailing(s[i+1:])
			case '\\':
				if i+1 >= len(s) {
					return "", errors.New("a \\ ends the line")
				}
				e, ok := envEscape[s[i+1]]
				if !ok {
					return "", fmt.Errorf("\\%c isn't an escape the driver reads", s[i+1])
				}
				b.WriteString(e)
				i++
			default:
				b.WriteByte(c)
			}
		}
		return "", errors.New("the double quote isn't closed on its line")
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "\t#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimRight(s, " \t")
	if strings.ContainsAny(s, `"'`) {
		return "", errors.New("a quote inside an unquoted value; quote the whole value")
	}
	return s, nil
}

func trailing(rest string) error {
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" || strings.HasPrefix(rest, "#") {
		return nil
	}
	return fmt.Errorf("text %q after the closing quote", rest)
}
