package fake

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/onejson"
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	maxNesting = 1000
	maxTo      = 4096
)

var customKeys = []string{"at", "body", "body_base64", "from", "headers", "kind", "meta", "to"}

var spyKeys = []string{"argv", "at", "dir", "env_names", "kind", "pid", "program", "secret_count", "secret_hits", "secret_places"}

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

func (d *Driver) parseLine(b []byte) (map[string]any, error) {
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
	if at, why := onejson.NotText(b); why != "" {
		return nil, problemf("holds %s at byte %d", why, at)
	}
	obj, isObject := v.(map[string]any)
	if !isObject {
		return nil, problemf("is a JSON %s, not an object", kind(v))
	}
	for _, k := range []string{fakerec.FieldSeq, fakerec.FieldTrunc} {
		if _, has := obj[k]; has {
			return nil, problemf("sets %s, which the driver sets as it reads; leave it out", k)
		}
	}
	if d.mode == ModeSpy {
		return parseSpy(obj)
	}
	return parseCustom(obj)
}

func parseCustom(obj map[string]any) (map[string]any, error) {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(customKeys, k) {
			return nil, problemf("has the key %q, which a mode custom entry doesn't have (it has %s); put anything else under meta", clip(k), strings.Join(customKeys, ", "))
		}
	}
	if k, has := obj["kind"]; has && k != "message" {
		return nil, problemf("has kind %s; a mode custom entry's kind is \"message\", or leave it out", show(k))
	}
	out := map[string]any{fakerec.FieldKind: "message"}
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
		at, err := checkAt(raw)
		if err != nil {
			return nil, err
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
	for _, name := range slices.Sorted(maps.Keys(obj)) {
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

func checkAt(raw any) (string, error) {
	at, isText := raw.(string)
	if !isText {
		return "", problemf("has at as a JSON %s; it must be RFC 3339 text, such as \"2026-12-04T13:33:32.462Z\"", kind(raw))
	}
	if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
		return "", problemf("has an at that isn't RFC 3339 text with a time zone, such as \"2026-12-04T13:33:32.462Z\"")
	}
	return at, nil
}

func parseSpy(obj map[string]any) (map[string]any, error) {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(spyKeys, k) {
			return nil, problemf("has the key %q, which a proctor-spy record doesn't have (it has %s)", clip(k), strings.Join(spyKeys, ", "))
		}
	}
	for _, k := range spyKeys {
		if _, has := obj[k]; !has {
			return nil, problemf("has no %s, which every proctor-spy record has (%s); write the file with the proctor-spy of this release", k, strings.Join(spyKeys, ", "))
		}
	}
	if obj["kind"] != "exec" {
		return nil, problemf("has kind %s; a proctor-spy record's kind is \"exec\"", show(obj["kind"]))
	}
	if _, err := checkAt(obj["at"]); err != nil {
		return nil, err
	}
	for _, k := range []string{"program", "dir"} {
		if _, isText := obj[k].(string); !isText {
			return nil, problemf("has %s as a JSON %s; it must be text", k, kind(obj[k]))
		}
	}
	for _, k := range []string{"pid", "secret_count"} {
		n, isNumber := obj[k].(json.Number)
		if _, err := fakerec.AfterValue(n); !isNumber || err != nil {
			return nil, problemf("has %s as %s; it must be a whole number", k, show(obj[k]))
		}
	}
	for _, k := range []string{"argv", "env_names", "secret_hits"} {
		list, isList := obj[k].([]any)
		if !isList {
			return nil, problemf("has %s as a JSON %s; it must be a list of texts", k, kind(obj[k]))
		}
		for _, e := range list {
			if _, isText := e.(string); !isText {
				return nil, problemf("has an element of %s that is a JSON %s; each must be text", k, kind(e))
			}
		}
	}
	places, isList := obj["secret_places"].([]any)
	if !isList {
		return nil, problemf("has secret_places as a JSON %s; it must be a list of { name, place }", kind(obj["secret_places"]))
	}
	for _, e := range places {
		pl, isObject := e.(map[string]any)
		_, nameText := pl["name"].(string)
		_, placeText := pl["place"].(string)
		if !isObject || len(pl) != 2 || !nameText || !placeText {
			return nil, problemf("has a secret_places element %s; each must be { name, place }, both text", clip(show(e)))
		}
	}
	return obj, nil
}

func (d *Driver) hide(m map[string]any) {
	if d.mode == ModeCustom {
		if h, ok := m["headers"].(map[string]any); ok {
			for _, name := range redact.Headers {
				if vals, has := h[name].([]any); has {
					for i := range vals {
						vals[i] = redact.Mark
					}
				}
			}
		}
	}
	for _, r := range d.redact {
		if child, has := m[r.segs[0].Name]; has {
			m[r.segs[0].Name] = redactAt(child, r.segs[1:])
		}
	}
}
