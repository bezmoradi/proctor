package simws

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MaxKept         = 1000
	MaxKeptBytes    = 64 << 20
	MaxMessagesKept = 1000
	MaxSessionText  = 1 << 20
	MaxTextKept     = 64 << 10
	MaxAnswer       = 100
	MaxAnswerBytes  = 12 << 20
	Redacted        = "[redacted]"
	messageOverhead = 64
)

type Message struct {
	Type      string `json:"type"`
	Bytes     int    `json:"bytes"`
	Text      string `json:"text,omitempty"`
	JSON      any    `json:"json,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

type Session struct {
	Seq               uint64              `json:"seq"`
	At                string              `json:"at"`
	Route             string              `json:"route"`
	Path              string              `json:"path"`
	TLS               bool                `json:"tls"`
	Query             map[string][]string `json:"query"`
	Headers           map[string][]string `json:"headers"`
	Status            int                 `json:"status"`
	Upgraded          bool                `json:"upgraded"`
	Subprotocol       string              `json:"subprotocol"`
	Script            string              `json:"script"`
	Open              bool                `json:"open"`
	Messages          []Message           `json:"messages"`
	MessagesTruncated bool                `json:"messages_truncated"`
	TextFrames        int                 `json:"text_frames"`
	BinaryFrames      int                 `json:"binary_frames"`
	BinaryBytes       int64               `json:"binary_bytes"`
	MinBinaryBytes    int                 `json:"min_binary_bytes"`
	MaxBinaryBytes    int                 `json:"max_binary_bytes"`
	Matched           []int               `json:"matched"`
	ClosedBy          string              `json:"closed_by"`
	CloseCode         int                 `json:"close_code"`
	CloseReason       string              `json:"close_reason"`

	textKept int
	size     int64
}

type Journal struct {
	mu       sync.Mutex
	sessions []*Session
	bytes    int64
	seq      uint64
	dropped  uint64
}

func (j *Journal) add(s *Session) uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	s.Seq = j.seq
	s.At = time.Now().UTC().Format(time.RFC3339Nano)
	s.size = 512
	for k, v := range s.Headers {
		s.size += int64(len(k))
		for _, e := range v {
			s.size += int64(len(e))
		}
	}
	j.sessions = append(j.sessions, s)
	j.bytes += s.size
	j.trim()
	return s.Seq
}

func (j *Journal) trim() {
	drop := 0
	for len(j.sessions)-drop > MaxKept || (j.bytes > MaxKeptBytes && len(j.sessions)-drop > 1) {
		j.bytes -= j.sessions[drop].size
		j.dropped = j.sessions[drop].Seq
		j.sessions[drop] = nil
		drop++
	}
	if drop > 0 {
		j.sessions = append([]*Session(nil), j.sessions[drop:]...)
	}
}

func (j *Journal) update(f func()) {
	j.mu.Lock()
	f()
	j.mu.Unlock()
}

func (j *Journal) record(s *Session, m Message, raw int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if m.Type == "binary" {
		s.BinaryFrames++
		s.BinaryBytes += int64(raw)
		if s.BinaryFrames == 1 || raw < s.MinBinaryBytes {
			s.MinBinaryBytes = raw
		}
		if raw > s.MaxBinaryBytes {
			s.MaxBinaryBytes = raw
		}
	} else {
		s.TextFrames++
	}
	kept := len(m.Text)
	if len(s.Messages) >= MaxMessagesKept || s.textKept+kept > MaxSessionText {
		s.MessagesTruncated = true
		return
	}
	s.textKept += kept
	s.Messages = append(s.Messages, m)
	grow := int64(kept + messageOverhead)
	if m.JSON != nil {
		grow += int64(kept)
	}
	s.size += grow
	j.bytes += grow
	j.trim()
}

func (j *Journal) last() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.seq
}

func (j *Journal) reset() {
	j.mu.Lock()
	j.sessions, j.bytes = nil, 0
	j.mu.Unlock()
}

type SessionsQuery struct {
	After uint64
	Route string
}

type SessionsAnswer struct {
	LastSeq      uint64            `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Unmatched    int               `json:"unmatched"`
	Recorded     int               `json:"recorded"`
	Sessions     []json.RawMessage `json:"sessions"`
}

func (j *Journal) query(q SessionsQuery) (SessionsAnswer, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	a := SessionsAnswer{LastSeq: j.seq, FirstKeptSeq: j.dropped + 1, Recorded: len(j.sessions), Sessions: []json.RawMessage{}}
	size := 0
	for _, s := range j.sessions {
		if s.Seq <= q.After {
			continue
		}
		if s.Route == "" {
			a.Unmatched++
		}
		if q.Route != "" && s.Route != q.Route {
			continue
		}
		a.Total++
		if a.More {
			continue
		}
		b, err := marshal(s)
		if err != nil {
			return SessionsAnswer{}, err
		}
		if len(a.Sessions) >= MaxAnswer || size+len(b) > MaxAnswerBytes {
			a.More = true
			continue
		}
		size += len(b)
		a.Sessions = append(a.Sessions, b)
	}
	return a, nil
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (rs *Routes) textMessage(data []byte) (Message, any, bool) {
	m := Message{Type: "text", Bytes: len(data)}
	parsed, isJSON := decodeJSON(data)
	if isJSON && len(rs.redactPaths) > 0 {
		kept := deepCopy(parsed)
		changed := false
		for _, p := range rs.redactPaths {
			var hit bool
			kept, hit = redactPath(kept, p)
			changed = changed || hit
		}
		if changed {
			m.Text = Redacted
			if len(data) <= MaxTextKept {
				m.JSON = kept
			} else {
				m.Truncated = true
			}
			return m, parsed, true
		}
	}
	m.Text, m.Truncated = cutText(data, MaxTextKept)
	if isJSON && !m.Truncated {
		m.JSON = parsed
	}
	return m, parsed, isJSON
}

func decodeJSON(b []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err == nil {
		return nil, false
	}
	return v, true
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

func cutText(b []byte, limit int) (string, bool) {
	if len(b) <= limit {
		return strings.ToValidUTF8(string(b), "\uFFFD"), false
	}
	cut := b[:limit]
	for i := 0; i < utf8.UTFMax-1 && len(cut) > 0 && !utf8.RuneStart(b[len(cut)]); i++ {
		cut = cut[:len(cut)-1]
	}
	return strings.ToValidUTF8(string(cut), "\uFFFD"), true
}
