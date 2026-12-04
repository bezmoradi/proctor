package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxNesting = 1000

var lineKeys = []string{"at", "body", "body_base64", "from", "headers", "meta", "to"}

type lineError struct {
	msg string
}

func (e *lineError) Error() string { return e.msg }

func problemf(format string, args ...any) error {
	return &lineError{msg: fmt.Sprintf(format, args...)}
}

func blank(b []byte) bool {
	return len(bytes.TrimSpace(b)) == 0
}

func parseLine(b []byte) (map[string]any, error) {
	if !utf8.Valid(b) {
		return nil, problemf("isn't UTF-8 text")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := jsonValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, problemf("holds more than one JSON value; write one object per line")
	}
	obj, isObject := v.(map[string]any)
	if !isObject {
		return nil, problemf("is a JSON %s, not an object", kind(v))
	}
	for _, k := range sortedKeys(obj) {
		if !slices.Contains(lineKeys, k) {
			return nil, problemf("has the key %q, which the notebook format doesn't have (it has %s); put anything else under meta", clip(k), strings.Join(lineKeys, ", "))
		}
	}
	out := map[string]any{}
	to, isText := obj["to"].(string)
	switch {
	case obj["to"] == nil:
		return nil, problemf("has no to, which every message needs: where it went, such as \"POST /v1/messages\" or a queue's name")
	case !isText:
		return nil, problemf("has to as a JSON %s; it must be text", kind(obj["to"]))
	case to == "":
		return nil, problemf("has an empty to")
	case len(to) > maxTo:
		return nil, problemf("has a to of %d bytes; at most %d are allowed", len(to), maxTo)
	}
	out["to"] = to
	if raw, has := obj["at"]; has {
		at, isText := raw.(string)
		if !isText {
			return nil, problemf("has at as a JSON %s; it must be RFC 3339 text, such as \"2026-12-04T13:33:32.462Z\"", kind(raw))
		}
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, problemf("has an at that isn't RFC 3339 text with a time zone, such as \"2026-12-04T13:33:32.462Z\"")
		}
		out["at"] = at
	}
	if raw, has := obj["from"]; has {
		from, isText := raw.(string)
		if !isText {
			return nil, problemf("has from as a JSON %s; it must be text", kind(raw))
		}
		out["from"] = from
	}
	if raw, has := obj["headers"]; has {
		h, err := headers(raw)
		if err != nil {
			return nil, err
		}
		out["headers"] = h
	}
	_, hasBody := obj["body"]
	raw64, has64 := obj["body_base64"]
	switch {
	case hasBody && has64:
		return nil, problemf("has both body and body_base64; give the one that holds what the application sent")
	case hasBody:
		out["body"] = obj["body"]
	case has64:
		s, isText := raw64.(string)
		if !isText {
			return nil, problemf("has body_base64 as a JSON %s; it must be standard base64 text", kind(raw64))
		}
		if _, err := base64.StdEncoding.Strict().DecodeString(s); err != nil {
			return nil, problemf("has a body_base64 that isn't standard base64 with padding")
		}
		out["body_base64"] = s
	}
	if raw, has := obj["meta"]; has {
		m, isObject := raw.(map[string]any)
		if !isObject {
			return nil, problemf("has meta as a JSON %s; it must be an object", kind(raw))
		}
		out["meta"] = m
	}
	return out, nil
}

func headers(raw any) (map[string]any, error) {
	obj, isObject := raw.(map[string]any)
	if !isObject {
		return nil, problemf("has headers as a JSON %s; it must be an object mapping each name to a text or a list of texts", kind(raw))
	}
	out := map[string]any{}
	for _, name := range sortedKeys(obj) {
		var vals []any
		switch x := obj[name].(type) {
		case string:
			vals = []any{x}
		case []any:
			for _, e := range x {
				if _, isText := e.(string); !isText {
					return nil, problemf("has a value of header %q that is a JSON %s; each must be text", clip(name), kind(e))
				}
			}
			vals = x
		default:
			return nil, problemf("has header %q as a JSON %s; it must be a text or a list of texts", clip(name), kind(x))
		}
		low := strings.ToLower(name)
		prev, _ := out[low].([]any)
		out[low] = append(prev, vals...)
	}
	return out, nil
}

func clip(s string) string {
	if len(s) <= 64 {
		return s
	}
	cut := 64
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case string:
		return "text"
	case []any:
		return "list"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func jsonValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxNesting {
		return nil, problemf("is nested deeper than %d levels", maxNesting)
	}
	at := dec.InputOffset()
	tok, err := dec.Token()
	if err != nil {
		return nil, jsonProblem(err, at)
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
				return nil, jsonProblem(err, at)
			}
			key, _ := kt.(string)
			if _, dup := obj[key]; dup {
				return nil, problemf("repeats the key %q", clip(key))
			}
			v, err := jsonValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, jsonProblem(err, dec.InputOffset())
		}
		return obj, nil
	case '[':
		list := []any{}
		for dec.More() {
			v, err := jsonValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, jsonProblem(err, dec.InputOffset())
		}
		return list, nil
	}
	return nil, problemf("isn't valid JSON near byte %d", dec.InputOffset())
}

func jsonProblem(err error, at int64) error {
	var se *json.SyntaxError
	switch {
	case errors.As(err, &se):
		return problemf("isn't valid JSON at byte %d", se.Offset)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return problemf("ends before its JSON value does")
	}
	return problemf("isn't valid JSON near byte %d", at)
}
