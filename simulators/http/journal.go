package simhttp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/fakerec"
)

const (
	MaxKept      = 10000
	MaxKeptBytes = 128 << 20
	MaxBodyKept  = 64 << 10
	MaxBodyRead  = 16 << 20
	Redacted     = "[redacted]"
	entrySlack   = 1 << 10
)

type Entry struct {
	Seq           uint64              `json:"seq"`
	Kind          string              `json:"kind"`
	At            string              `json:"at"`
	Truncated     bool                `json:"truncated"`
	Route         string              `json:"route"`
	Method        string              `json:"method"`
	Host          string              `json:"host"`
	Path          string              `json:"path"`
	TLS           bool                `json:"tls"`
	Query         map[string][]string `json:"query"`
	Headers       map[string][]string `json:"headers"`
	Body          json.RawMessage     `json:"body,omitempty"`
	BodyText      *string             `json:"body_text,omitempty"`
	BodyTruncated bool                `json:"body_truncated"`
	BodyInvalid   string              `json:"body_invalid,omitempty"`
	BodyBytes     int64               `json:"body_bytes"`
	BodySHA256    map[string]any      `json:"body_sha256,omitempty"`
	Status        int                 `json:"status"`
	Fault         bool                `json:"fault"`
	Refused       string              `json:"refused,omitempty"`

	size int64
}

type Journal struct {
	mu      sync.Mutex
	entries []*Entry
	bytes   int64
	seq     uint64
	dropped uint64
}

func (j *Journal) add(e *Entry) uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	e.Seq = j.seq
	j.entries = append(j.entries, e)
	j.bytes += e.size
	drop := 0
	for len(j.entries)-drop > MaxKept || (j.bytes > MaxKeptBytes && len(j.entries)-drop > 1) {
		j.bytes -= j.entries[drop].size
		j.dropped = j.entries[drop].Seq
		j.entries[drop] = nil
		drop++
	}
	if drop > 0 {
		j.entries = append([]*Entry(nil), j.entries[drop:]...)
	}
	return e.Seq
}

func (j *Journal) answered(e *Entry, status int, fault bool) {
	j.mu.Lock()
	e.Status, e.Fault = status, fault
	j.mu.Unlock()
}

func (j *Journal) last() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.seq
}

func (j *Journal) reset() {
	j.mu.Lock()
	j.entries, j.bytes = nil, 0
	j.mu.Unlock()
}

func (j *Journal) query(sc fakerec.Scope) (fakerec.Answer, error) {
	j.mu.Lock()
	snapshot := make([]Entry, 0, len(j.entries))
	for _, e := range j.entries {
		if e.Seq > sc.After {
			snapshot = append(snapshot, *e)
		}
	}
	last, first := j.seq, j.dropped+1
	j.mu.Unlock()
	b := fakerec.NewBuilder(sc, "body", "body_text", "body_sha256")
	b.Dropped(first, fmt.Sprintf("the sim's log, which keeps the newest %d requests and %d MiB", MaxKept, MaxKeptBytes>>20))
	for i := range snapshot {
		rec, err := fakerec.ToRecord(&snapshot[i])
		if err != nil {
			return fakerec.Answer{}, err
		}
		if err := b.Add(snapshot[i].Seq, rec); err != nil {
			return fakerec.Answer{}, err
		}
	}
	return b.Finish(last, 0), nil
}

type capture struct {
	raw   []byte
	total int64
	sum   [sha256.Size]byte
	value any
	json  bool
}

func readBody(r io.Reader) capture {
	var c capture
	buf := &bytes.Buffer{}
	h := sha256.New()
	tee := io.TeeReader(r, h)
	n, _ := io.Copy(buf, io.LimitReader(tee, MaxBodyRead))
	rest, _ := io.Copy(io.Discard, tee)
	c.raw, c.total = buf.Bytes(), n+rest
	h.Sum(c.sum[:0])
	if len(c.raw) > 0 && c.total <= MaxBodyRead {
		if v, reason, _ := parseJSON(c.raw); reason == "" {
			c.value, c.json = v, true
		}
	}
	return c
}

func (rs *Routes) entry(r *http.Request, route string, rt *Route, body capture) *Entry {
	e := &Entry{
		Kind:      "request",
		At:        time.Now().UTC().Format(time.RFC3339Nano),
		Route:     route,
		Method:    r.Method,
		Host:      r.Host,
		Path:      r.URL.EscapedPath(),
		TLS:       r.TLS != nil,
		Query:     map[string][]string{},
		Headers:   map[string][]string{},
		BodyBytes: body.total,
	}
	for name, values := range r.URL.Query() {
		kept := append([]string(nil), values...)
		if rs.redactQuery[name] {
			for i := range kept {
				kept[i] = Redacted
			}
		}
		e.Query[name] = kept
		e.size += int64(len(name))
		for _, v := range kept {
			e.size += int64(len(v))
		}
	}
	for name, values := range r.Header {
		lower := strings.ToLower(name)
		for _, v := range values {
			if rs.redactHeaders[lower] {
				v = Redacted
			}
			e.Headers[lower] = append(e.Headers[lower], v)
			e.size += int64(len(lower) + len(v))
		}
	}
	kept := rs.redactBody(body)
	limit := MaxBodyKept
	if rt != nil && rt.record != nil {
		limit = rt.record.kept
		var cut bool
		if e.BodySHA256, cut = rt.record.hashes(body, kept.changed); cut {
			e.Truncated = true
		}
		if len(e.BodySHA256) == 0 {
			e.BodySHA256 = nil
		}
	}
	if probe, err := json.Marshal(e); err == nil {
		limit = max(0, min(limit, fakerec.MaxEntryBytes-len(probe)-entrySlack))
	}
	rs.keepBody(e, r.Header.Get("Content-Type"), body, kept, limit)
	e.Truncated = e.Truncated || e.BodyTruncated
	e.size += int64(len(e.Body))
	for _, v := range e.BodySHA256 {
		if list, isList := v.([]string); isList {
			e.size += int64(len(list) * sha256.Size * 2)
		} else {
			e.size += sha256.Size * 2
		}
	}
	if e.BodyText != nil {
		e.size += int64(len(*e.BodyText))
	}
	return e
}

type keptBody struct {
	value   any
	text    []byte
	changed bool
}

func (rs *Routes) redactBody(body capture) keptBody {
	var k keptBody
	k.text = rs.redactFormText(body.raw)
	if !body.json {
		k.changed = !bytes.Equal(k.text, body.raw)
		return k
	}
	k.value = body.value
	if len(rs.redactPaths) > 0 {
		k.value = copyJSON(body.value)
	}
	for _, p := range rs.redactPaths {
		if redactPath(k.value, p) {
			k.changed = true
		}
	}
	return k
}

func copyJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = copyJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = copyJSON(e)
		}
		return out
	}
	return v
}

func (rs *Routes) keepBody(e *Entry, contentType string, body capture, k keptBody, limit int) {
	if len(body.raw) == 0 {
		return
	}
	text := func(b []byte, cut bool) {
		s := cutEncoded(b, limit)
		e.BodyText = &s
		e.BodyTruncated = cut || len(s) < len(b)
	}
	if body.json {
		b, err := json.Marshal(k.value)
		if err == nil && len(b) <= limit {
			e.Body = b
			return
		}
		if err == nil {
			text(b, true)
			return
		}
	}
	raw := k.text
	if body.total > MaxBodyRead {
		text(raw, true)
		return
	}
	_, reason, syntaxOK := parseJSON(body.raw)
	text(raw, false)
	if syntaxOK || claimsJSON(contentType) {
		e.BodyInvalid = reason
	}
}

func (rs *Routes) redactFormText(b []byte) []byte {
	if len(rs.redactForm) == 0 {
		return b
	}
	pairs := bytes.Split(b, []byte("&"))
	changed := false
	for i, p := range pairs {
		key, _, hasValue := bytes.Cut(p, []byte("="))
		name, err := url.QueryUnescape(string(key))
		if err != nil || !rs.redactForm[name] || !hasValue {
			continue
		}
		pairs[i] = append(append(append([]byte(nil), key...), '='), Redacted...)
		changed = true
	}
	if !changed {
		return b
	}
	return bytes.Join(pairs, []byte("&"))
}

func redactPath(v any, path []string) bool {
	changed := false
	switch x := v.(type) {
	case map[string]any:
		val, ok := x[path[0]]
		switch {
		case !ok:
		case len(path) == 1:
			x[path[0]] = Redacted
			changed = true
		default:
			changed = redactPath(val, path[1:])
		}
	case []any:
		for _, e := range x {
			if redactPath(e, path) {
				changed = true
			}
		}
	}
	return changed
}

func claimsJSON(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func cutEncoded(b []byte, limit int) string {
	n := 0
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		cost := size
		switch {
		case r == utf8.RuneError && size == 1:
			cost = len(`\ufffd`)
		case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
			cost = len(`\n`)
		case r < ' ' || r == '<' || r == '>' || r == '&' || r == '\u2028' || r == '\u2029':
			cost = len(`\u003c`)
		}
		if n+cost > limit {
			return string(b[:i])
		}
		n += cost
		i += size
	}
	return string(b)
}

func parseJSON(b []byte) (value any, reason string, syntaxOK bool) {
	v, err := decodeJSON(b)
	if err != nil {
		return nil, err.Error(), false
	}
	if k, dup := duplicateKey(b); dup {
		return nil, fmt.Sprintf("duplicate object key %q", k), true
	}
	return v, "", true
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

func duplicateKey(b []byte) (string, bool) {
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
