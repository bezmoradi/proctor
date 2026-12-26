package language

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	mostNested = 4_000
	mostText   = 4_096
)

type open struct {
	members map[string]bool
	value   bool
	name    string
	at      int
}

func (o open) where() string {
	if o.members == nil {
		return "[" + strconv.Itoa(o.at) + "]"
	}
	return "." + o.name
}

func pathOf(inside []open) string {
	const ends = 4
	var out strings.Builder
	for i, o := range inside {
		if i == ends && len(inside) > 2*ends {
			out.WriteString("…")
		}
		if i < ends || i >= len(inside)-ends {
			out.WriteString(o.where())
		}
	}
	if out.Len() == 0 {
		return "the answer"
	}
	return strings.TrimPrefix(out.String(), ".")
}

func scan(data []byte, most int) error {
	if len(data) == 0 {
		return errors.New("it has no fact")
	}
	if !utf8.Valid(data) {
		return errors.New("it isn't UTF-8 text")
	}
	in := json.NewDecoder(bytes.NewReader(data))
	in.UseNumber()
	var inside []open
	for values := 0; ; {
		token, err := in.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if token == json.Delim('}') || token == json.Delim(']') {
			inside = inside[:len(inside)-1]
			continue
		}
		if text, ok := token.(string); ok && len(text) > mostText {
			return fmt.Errorf("%s: a text has %d bytes, and a text may have %d", pathOf(inside), len(text), mostText)
		}
		if n := len(inside); n > 0 {
			top := &inside[n-1]
			if top.members != nil && !top.value {
				if err := top.member(token.(string)); err != nil {
					return fmt.Errorf("%s: %w", pathOf(inside[:n-1]), err)
				}
				continue
			}
			top.value = false
			top.at++
		}
		if token == nil {
			return fmt.Errorf("%s: it is null; leave the member out when it is empty", pathOf(inside))
		}
		if values++; values > most {
			return fmt.Errorf("it holds more than %d values, the most Proctor reads", most)
		}
		switch token {
		case json.Delim('{'):
			inside = append(inside, open{members: map[string]bool{}})
		case json.Delim('['):
			inside = append(inside, open{at: -1})
		}
		if len(inside) > mostNested {
			return fmt.Errorf("it is nested more than %d deep, the deepest Proctor reads", mostNested)
		}
	}
}

func (o *open) member(name string) error {
	for _, r := range name {
		if (r < 'a' || r > 'z') && r != '_' {
			return fmt.Errorf("unknown member %q", name)
		}
	}
	if o.members[name] {
		return fmt.Errorf("the member %q stands twice in one object", name)
	}
	o.members[name], o.value, o.name = true, true, name
	return nil
}

func decode(data []byte, most int, out any) error {
	if err := scan(data, most); err != nil {
		return err
	}
	in := json.NewDecoder(bytes.NewReader(data))
	in.DisallowUnknownFields()
	err := in.Decode(out)
	if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return fmt.Errorf("%s holds a %s where %s belongs", wrong.Field, wrong.Value, word(wrong.Type))
	}
	if err != nil {
		if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return errors.New("unknown member " + name)
		}
		return err
	}
	return nil
}

func word(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Slice:
		return "a list"
	case reflect.Struct:
		return "an object"
	case reflect.Bool:
		return "true or false"
	case reflect.String:
		return "text"
	}
	return "a whole number"
}
