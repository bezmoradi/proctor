package simmcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

const (
	MaxKept      = 10000
	MaxKeptBytes = 64 << 20
	MaxTextKept  = 64 << 10
	Redacted     = "[redacted]"
	overhead     = 256
)

type Session struct {
	Seq             uint64              `json:"seq"`
	Kind            string              `json:"kind"`
	At              string              `json:"at"`
	Truncated       bool                `json:"truncated"`
	Server          string              `json:"server"`
	Session         string              `json:"session"`
	Transport       string              `json:"transport"`
	Headers         map[string][]string `json:"headers"`
	ClientInfo      any                 `json:"client_info"`
	ProtocolVersion string              `json:"protocol_version"`
	Capabilities    any                 `json:"capabilities"`
	Open            bool                `json:"open"`
	ClosedBy        string              `json:"closed_by"`
	GetStreams      int                 `json:"get_streams"`
	Script          string              `json:"script"`

	size int64
}

type Message struct {
	Seq           uint64 `json:"seq"`
	Kind          string `json:"kind"`
	At            string `json:"at"`
	Truncated     bool   `json:"truncated"`
	Server        string `json:"server"`
	Session       string `json:"session"`
	Transport     string `json:"transport"`
	Type          string `json:"type"`
	ID            any    `json:"id,omitempty"`
	Method        string `json:"method"`
	Params        any    `json:"params,omitempty"`
	Result        any    `json:"result,omitempty"`
	Error         any    `json:"error,omitempty"`
	ReplyToMethod string `json:"reply_to_method"`
	Rule          int    `json:"rule"`
	Unmatched     bool   `json:"unmatched"`
	Script        string `json:"script"`
	Refused       string `json:"refused"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated"`
	Status        int    `json:"status"`
	Cancelled     bool   `json:"cancelled"`

	size int64
}

type entry interface {
	seq() uint64
	bytes() int64
}

func (s *Session) seq() uint64    { return s.Seq }
func (s *Session) bytes() int64   { return s.size }
func (m *Message) seq() uint64    { return m.Seq }
func (m *Message) bytes() int64   { return m.size }
func (s *Session) stamp(n uint64) { s.Seq, s.At = n, now() }
func (m *Message) stamp(n uint64) { m.Seq, m.At = n, now() }

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

type Journal struct {
	mu      sync.Mutex
	entries []entry
	bytes   int64
	seq     uint64
	dropped uint64
}

func (j *Journal) addSession(s *Session) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	s.stamp(j.seq)
	s.Kind = "session"
	s.size = overhead
	for k, v := range s.Headers {
		s.size += int64(len(k))
		for _, e := range v {
			s.size += int64(len(e))
		}
	}
	j.push(s)
}

func (j *Journal) addMessage(m *Message, raw int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	m.stamp(j.seq)
	m.Kind = "message"
	m.size = overhead + int64(len(m.Text))
	if !m.TextTruncated && m.Text == "" {
		m.size += int64(raw)
	}
	j.push(m)
}

func (j *Journal) push(e entry) {
	j.entries = append(j.entries, e)
	j.bytes += e.bytes()
	drop := 0
	for len(j.entries)-drop > MaxKept || (j.bytes > MaxKeptBytes && len(j.entries)-drop > 1) {
		j.bytes -= j.entries[drop].bytes()
		j.dropped = j.entries[drop].seq()
		j.entries[drop] = nil
		drop++
	}
	if drop > 0 {
		j.entries = append([]entry(nil), j.entries[drop:]...)
	}
}

func (j *Journal) update(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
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
	defer j.mu.Unlock()
	b := fakerec.NewBuilder(sc, "params", "result", "error", "text")
	b.Dropped(j.dropped+1, fmt.Sprintf("the sim's log, which keeps the newest %d entries and %d MiB", MaxKept, MaxKeptBytes>>20))
	unmatched := 0
	for _, e := range j.entries {
		if e.seq() <= sc.After {
			continue
		}
		if m, ok := e.(*Message); ok && m.Unmatched {
			unmatched++
		}
		rec, err := fakerec.ToRecord(e)
		if err != nil {
			return fakerec.Answer{}, err
		}
		if err := b.Add(e.seq(), rec); err != nil {
			return fakerec.Answer{}, err
		}
	}
	a := b.Finish(j.seq, 0)
	a.Unmatched = unmatched
	return a, nil
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}

func redactPath(v any, path []string) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		val, ok := x[path[0]]
		if !ok {
			return v, false
		}
		if len(path) == 1 {
			x[path[0]] = Redacted
			return v, true
		}
		nv, hit := redactPath(val, path[1:])
		x[path[0]] = nv
		return v, hit
	case []any:
		found := false
		for i := range x {
			var hit bool
			x[i], hit = redactPath(x[i], path)
			found = found || hit
		}
		return v, found
	}
	return v, false
}

func cutText(b []byte) (string, bool) {
	if len(b) <= MaxTextKept {
		return strings.ToValidUTF8(string(b), "�"), false
	}
	cut := b[:MaxTextKept]
	for i := 0; i < utf8.UTFMax-1 && len(cut) > 0 && !utf8.RuneStart(b[len(cut)]); i++ {
		cut = cut[:len(cut)-1]
	}
	return strings.ToValidUTF8(string(cut), "�"), true
}

func (f *File) hide(msg map[string]any) (map[string]any, bool) {
	if len(f.redactPaths) == 0 {
		return msg, false
	}
	kept, changed := deepCopy(msg).(map[string]any), false
	for _, p := range f.redactPaths {
		_, hit := redactPath(kept, p)
		changed = changed || hit
	}
	return kept, changed
}

func (f *File) keepClient(s *Session, initialize map[string]any) {
	kept, _ := f.hide(initialize)
	params, isObject := kept["params"].(map[string]any)
	if !isObject {
		return
	}
	s.ClientInfo, s.Capabilities = params["clientInfo"], params["capabilities"]
	s.ProtocolVersion, _ = params["protocolVersion"].(string)
}

func (f *File) keepUnread(m *Message, raw []byte, meantAsJSON bool) {
	m.Text, m.TextTruncated = cutText(raw)
	m.Truncated = m.TextTruncated
	if meantAsJSON && len(f.redactPaths) > 0 {
		m.Text = Redacted
	}
}

func (f *File) keep(m *Message, msg map[string]any, raw []byte) {
	kept, changed := f.hide(msg)
	if len(raw) > MaxTextKept && len(f.redactPaths) > 0 && !changed {
		_, changed = onejson.DuplicateKey(raw)
	}
	switch {
	case len(raw) > MaxTextKept && changed:
		m.Text, m.Truncated = Redacted, true
	case len(raw) > MaxTextKept:
		m.Text, m.TextTruncated = cutText(raw)
		m.Truncated = true
	default:
		m.Params, m.Result, m.Error = kept["params"], kept["result"], kept["error"]
	}
}
