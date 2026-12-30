package onejson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func Decode(b []byte) (any, error) {
	v, err := decode(b)
	if err == nil {
		err = notText(b)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func Unmarshal(b []byte, out any) error {
	if err := json.Unmarshal(b, out); err != nil {
		return err
	}
	return notText(b)
}

func notText(b []byte) error {
	if at, why := NotText(b); why != "" {
		return fmt.Errorf("%s at byte %d", why, at)
	}
	return nil
}

func NotText(validJSON []byte) (at int, why string) {
	for at < len(validJSON) {
		if validJSON[at] == '\\' {
			unit, size := escaped(validJSON[at:])
			if utf16.IsSurrogate(unit) {
				low, more := escaped(validJSON[at+size:])
				if utf16.DecodeRune(unit, low) == utf8.RuneError {
					return at, "half a character (" + string(validJSON[at:at+size]) + ")"
				}
				size += more
			}
			at += size
			continue
		}
		r, size := utf8.DecodeRune(validJSON[at:])
		if r == utf8.RuneError && size == 1 {
			return at, "invalid UTF-8"
		}
		at += size
	}
	return at, ""
}

func escaped(b []byte) (unit rune, size int) {
	const short, long = len(`\n`), len(`\u0000`)
	if len(b) < long || b[0] != '\\' || b[1] != 'u' {
		return 0, short
	}
	n, err := strconv.ParseUint(string(b[2:long]), 16, 16)
	if err != nil {
		return 0, short
	}
	return rune(n), long
}

func decode(b []byte) (any, error) {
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

func DecodeStrict(b []byte) (value any, reason string, syntaxOK bool) {
	v, err := decode(b)
	if err != nil {
		return nil, err.Error(), false
	}
	if why := notText(b); why != nil {
		return nil, why.Error(), true
	}
	if k, dup := DuplicateKey(b); dup {
		return nil, fmt.Sprintf("duplicate object key %q", k), true
	}
	return v, "", true
}

func Meant(contentType string, b []byte) bool {
	return Claimed(contentType) || Looks(b)
}

func Claimed(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func Looks(b []byte) bool {
	b = bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\uFEFF")))
	return len(b) > 0 && (b[0] == '{' || b[0] == '[')
}

func DuplicateKey(b []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	type frame struct {
		obj    bool
		seen   map[string]bool
		expKey bool
	}
	var stack []*frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if top != nil && top.obj && top.expKey {
			if d, ok := tok.(json.Delim); ok && d == '}' {
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].obj {
					stack[len(stack)-1].expKey = true
				}
				continue
			}
			k := tok.(string)
			if top.seen[k] {
				return k, true
			}
			top.seen[k] = true
			top.expKey = false
			continue
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{':
				stack = append(stack, &frame{obj: true, seen: map[string]bool{}, expKey: true})
				continue
			case '[':
				stack = append(stack, &frame{})
				continue
			case ']':
				stack = stack[:len(stack)-1]
			}
		}
		if len(stack) > 0 && stack[len(stack)-1].obj {
			stack[len(stack)-1].expKey = true
		}
		if len(stack) == 0 && !dec.More() {
			return "", false
		}
	}
}
