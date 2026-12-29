package simoidc

import (
	"bytes"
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
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	MaxKept      = 10000
	MaxKeptBytes = 64 << 20
	MaxBodyKept  = 64 << 10
	MaxBodyRead  = 1 << 20

	betweenFields = ";\r\n"
	neverInNames  = betweenFields + " \t\"'{}<>"
)

type Entry struct {
	Seq           uint64              `json:"seq"`
	Kind          string              `json:"kind"`
	At            string              `json:"at"`
	Truncated     bool                `json:"truncated"`
	Endpoint      string              `json:"endpoint"`
	Method        string              `json:"method"`
	Host          string              `json:"host"`
	Path          string              `json:"path"`
	TLS           bool                `json:"tls"`
	Query         map[string][]string `json:"query"`
	Headers       map[string][]string `json:"headers"`
	Form          map[string][]string `json:"form"`
	BodyText      *string             `json:"body_text,omitempty"`
	BodyBytes     int64               `json:"body_bytes"`
	BodyTruncated bool                `json:"body_truncated"`
	Client        string              `json:"client"`
	User          string              `json:"user"`
	Status        int                 `json:"status"`
	Error         string              `json:"error"`
	Login         string              `json:"login"`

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

func (j *Journal) answered(e *Entry, x *exchange) {
	j.mu.Lock()
	e.Status, e.Error, e.Client, e.User, e.Login = x.status, x.errCode, x.client, x.user, x.login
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
	b := fakerec.NewBuilder(sc, "body_text")
	b.Dropped(first, fmt.Sprintf("the sim's log, which keeps the newest %d requests and %d MiB", MaxKept, MaxKeptBytes>>20))
	unmatched := 0
	for i := range snapshot {
		e := &snapshot[i]
		if e.Endpoint == "" {
			unmatched++
		}
		e.Truncated = e.BodyTruncated
		rec, err := fakerec.ToRecord(e)
		if err != nil {
			return fakerec.Answer{}, err
		}
		if err := b.Add(e.Seq, rec); err != nil {
			return fakerec.Answer{}, err
		}
	}
	a := b.Finish(last, 0)
	a.Unmatched = unmatched
	return a, nil
}

type body struct {
	raw      []byte
	total    int64
	form     url.Values
	isForm   bool
	formErr  bool
	tooLarge bool
}

func readBody(r *http.Request) body {
	var b body
	if r.Body == nil {
		return b
	}
	buf := &bytes.Buffer{}
	n, _ := io.Copy(buf, io.LimitReader(r.Body, MaxBodyRead+1))
	rest, _ := io.Copy(io.Discard, io.LimitReader(r.Body, 16<<20))
	b.raw, b.total = buf.Bytes(), n+rest
	if b.total > MaxBodyRead {
		b.tooLarge = true
		return b
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err == nil && mt == "application/x-www-form-urlencoded" {
		b.isForm = true
		v, err := url.ParseQuery(string(b.raw))
		if err != nil {
			b.formErr = true
		} else {
			b.form = v
		}
	}
	return b
}

func (c *Config) entry(r *http.Request, endpoint string, b body) *Entry {
	e := &Entry{
		Kind:      "request",
		At:        time.Now().UTC().Format(time.RFC3339Nano),
		Endpoint:  endpoint,
		Method:    r.Method,
		Host:      r.Host,
		Path:      r.URL.EscapedPath(),
		TLS:       r.TLS != nil,
		Query:     map[string][]string{},
		Headers:   map[string][]string{},
		Form:      map[string][]string{},
		BodyBytes: b.total,
	}
	keep := func(dst map[string][]string, name string, values []string, hide bool) {
		for _, v := range values {
			if hide {
				v = redact.Mark
			}
			dst[name] = append(dst[name], v)
			e.size += int64(len(name) + len(v))
		}
	}
	for name, values := range r.URL.Query() {
		keep(e.Query, name, values, c.redactQuery[name])
	}
	for name, values := range r.Header {
		lower := strings.ToLower(name)
		keep(e.Headers, lower, values, c.redactHeaders[lower])
	}
	switch text, readable := c.formText(b.raw); {
	case b.form != nil && readable:
		for name, values := range b.form {
			keep(e.Form, name, values, c.redactForm[name])
		}
	case len(b.raw) > 0:
		s := cutText(text, MaxBodyKept)
		e.BodyText = &s
		e.BodyTruncated = len(b.raw) > MaxBodyKept || b.tooLarge
		e.size += int64(len(s))
	}
	return e
}

func (c *Config) formText(b []byte) (text []byte, readable bool) {
	pairs := bytes.Split(b, []byte("&"))
	for i, p := range pairs {
		key, value, hasValue := bytes.Cut(p, []byte("="))
		name, err := url.QueryUnescape(string(key))
		if err != nil {
			name = string(key)
		}
		if strings.ContainsAny(name, neverInNames) || bytes.ContainsAny(bytes.TrimSpace(value), betweenFields) {
			return []byte(redact.Mark), false
		}
		if c.redactForm[name] && hasValue {
			pairs[i] = append(append(append([]byte(nil), key...), '='), redact.Mark...)
		}
	}
	return bytes.Join(pairs, []byte("&")), true
}

func cutText(b []byte, limit int) string {
	if len(b) <= limit {
		return strings.ToValidUTF8(string(b), "�")
	}
	end := limit
	for end > 0 && end > limit-utf8.UTFMax && !utf8.RuneStart(b[end]) {
		end--
	}
	return strings.ToValidUTF8(string(b[:end]), "�")
}
