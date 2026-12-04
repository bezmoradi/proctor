package simoidc

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MaxKept        = 10000
	MaxKeptBytes   = 64 << 20
	MaxBodyKept    = 64 << 10
	MaxBodyRead    = 1 << 20
	MaxAnswer      = 100
	MaxAnswerBytes = 12 << 20
	Redacted       = "[redacted]"
)

type Entry struct {
	Seq           uint64              `json:"seq"`
	At            string              `json:"at"`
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

type ReceivedQuery struct {
	After    uint64
	Endpoint string
	Client   string
}

type ReceivedAnswer struct {
	LastSeq      uint64            `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Unmatched    int               `json:"unmatched"`
	Recorded     int               `json:"recorded"`
	Requests     []json.RawMessage `json:"requests"`
}

func (j *Journal) query(q ReceivedQuery) (ReceivedAnswer, error) {
	j.mu.Lock()
	snapshot := make([]Entry, 0, len(j.entries))
	for _, e := range j.entries {
		if e.Seq > q.After {
			snapshot = append(snapshot, *e)
		}
	}
	a := ReceivedAnswer{LastSeq: j.seq, FirstKeptSeq: j.dropped + 1, Recorded: len(j.entries), Requests: []json.RawMessage{}}
	j.mu.Unlock()
	size := 0
	for i := range snapshot {
		e := &snapshot[i]
		if e.Endpoint == "" {
			a.Unmatched++
		}
		if q.Endpoint != "" && e.Endpoint != q.Endpoint || q.Client != "" && e.Client != q.Client {
			continue
		}
		a.Total++
		if a.More {
			continue
		}
		b, err := json.Marshal(e)
		if err != nil {
			return ReceivedAnswer{}, err
		}
		if len(a.Requests) >= MaxAnswer || size+len(b) > MaxAnswerBytes {
			a.More = true
			continue
		}
		size += len(b)
		a.Requests = append(a.Requests, b)
	}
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
				v = Redacted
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
	switch {
	case b.form != nil:
		for name, values := range b.form {
			keep(e.Form, name, values, c.redactForm[name])
		}
	case len(b.raw) > 0:
		s := cutText(b.raw, MaxBodyKept)
		if b.isForm {
			s = cutText(c.redactFormText(b.raw), MaxBodyKept)
		}
		e.BodyText = &s
		e.BodyTruncated = len(b.raw) > MaxBodyKept || b.tooLarge
		e.size += int64(len(s))
	}
	return e
}

func (c *Config) redactFormText(b []byte) []byte {
	pairs := bytes.Split(b, []byte("&"))
	for i, p := range pairs {
		key, _, hasValue := bytes.Cut(p, []byte("="))
		name, err := url.QueryUnescape(string(key))
		if err == nil && c.redactForm[name] && hasValue {
			pairs[i] = append(append(append([]byte(nil), key...), '='), Redacted...)
		}
	}
	return bytes.Join(pairs, []byte("&"))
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
