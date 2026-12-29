package simhttp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/onejson"
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	MaxKept      = 10000
	MaxKeptBytes = 128 << 20
	MaxBodyKept  = 64 << 10
	MaxBodyRead  = 16 << 20
	entrySlack   = 1 << 10
	unbuiltKept  = 100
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
	FaultID       string              `json:"fault_id"`
	Refused       string              `json:"refused,omitempty"`
	Unbuilt       string              `json:"unbuilt,omitempty"`

	bodyHides bool
	size      int64
}

func (e *Entry) refuse(why *refusal) {
	e.Refused = why.Error()
	if e.bodyHides {
		e.Refused = why.at(why.unquoted)
	}
}

type Journal struct {
	mu      sync.Mutex
	entries []*Entry
	bytes   int64
	seq     uint64
	dropped uint64
	failed  []fakerec.UnbuiltAnswer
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

func (j *Journal) answered(e *Entry, status int, fault *Fault) {
	j.mu.Lock()
	e.Status, e.Fault, e.FaultID = status, fault != nil, fault.id()
	j.mu.Unlock()
}

func (j *Journal) unbuilt(e *Entry, which string, why error, fault *Fault) {
	j.mu.Lock()
	e.Unbuilt = fmt.Sprintf("%s could not be built: %v", which, why)
	e.Status, e.Fault, e.FaultID = http.StatusInternalServerError, fault != nil, fault.id()
	j.failed = append(j.failed, fakerec.UnbuiltAnswer{Seq: e.Seq, Method: e.Method, Path: e.Path, Route: e.Route, Why: e.Unbuilt})
	if len(j.failed) > unbuiltKept {
		j.failed = slices.Delete(j.failed, 0, 1)
	}
	j.mu.Unlock()
}

func (j *Journal) unbuiltAfter(seq uint64) fakerec.UnbuiltReport {
	j.mu.Lock()
	defer j.mu.Unlock()
	last := j.seq
	out := fakerec.UnbuiltReport{LastSeq: &last}
	for _, a := range j.failed {
		if a.Seq > seq && (out.First == nil || a.Seq < out.First.Seq) {
			out.First = &a
		}
	}
	return out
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
		if v, reason, _ := onejson.DecodeStrict(c.raw); reason == "" {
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
				kept[i] = redact.Mark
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
				v = redact.Mark
			}
			e.Headers[lower] = append(e.Headers[lower], v)
			e.size += int64(len(lower) + len(v))
		}
	}
	kept := rs.redactBody(r.Header.Get("Content-Type"), body)
	e.bodyHides = kept.changed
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
	hidden  bool
}

func (rs *Routes) redactBody(contentType string, body capture) keptBody {
	var k keptBody
	k.text = rs.redactFormText(body.raw)
	if !body.json {
		k.hidden = len(rs.redactPaths) > 0 && onejson.Meant(contentType, body.raw)
		k.changed = k.hidden || !bytes.Equal(k.text, body.raw)
		return k
	}
	k.value, k.changed = redact.Fields(body.value, rs.redactPaths)
	return k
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
	text(k.text, body.total > MaxBodyRead)
	if k.hidden {
		hidden := redact.Mark
		e.BodyText = &hidden
	}
	if body.total > MaxBodyRead {
		return
	}
	_, reason, syntaxOK := onejson.DecodeStrict(body.raw)
	if !syntaxOK && !onejson.Claimed(contentType) {
		return
	}
	switch {
	case !k.hidden:
		e.BodyInvalid = reason
	case syntaxOK && holdsNoText(body.raw):
		e.BodyInvalid = "the body holds a broken or half character"
	case syntaxOK:
		e.BodyInvalid = "an object holds a key twice"
	default:
		e.BodyInvalid = "the body doesn't parse as one JSON value"
	}
}

func holdsNoText(validJSON []byte) bool {
	_, why := onejson.NotText(validJSON)
	return why != ""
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
		pairs[i] = append(append(append([]byte(nil), key...), '='), redact.Mark...)
		changed = true
	}
	if !changed {
		return b
	}
	return bytes.Join(pairs, []byte("&"))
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
