package simgrpc

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/grpc/metadata"

	"github.com/bezmoradi/proctor/protocol/fakerec"
)

const (
	MaxKept        = 10000
	MaxKeptBytes   = 128 << 20
	MaxMessageKept = 64 << 10
	Redacted       = "[redacted]"
)

type Entry struct {
	Seq              uint64              `json:"seq"`
	Kind             string              `json:"kind"`
	At               string              `json:"at"`
	Truncated        bool                `json:"truncated"`
	Route            string              `json:"route"`
	Method           string              `json:"method"`
	TLS              bool                `json:"tls"`
	Metadata         map[string][]string `json:"metadata"`
	Message          json.RawMessage     `json:"message"`
	MessageText      *string             `json:"message_text,omitempty"`
	MessageTruncated bool                `json:"message_truncated"`
	MessageInvalid   string              `json:"message_invalid,omitempty"`
	MessageBytes     int64               `json:"message_bytes"`
	UnknownFields    bool                `json:"unknown_fields"`
	Code             string              `json:"code"`
	Sent             int                 `json:"sent"`
	Fault            bool                `json:"fault"`
	FaultID          string              `json:"fault_id"`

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

func (j *Journal) answered(e *Entry, code string, sent int, fault *Fault) {
	j.mu.Lock()
	e.Code, e.Sent, e.Fault, e.FaultID = code, sent, fault != nil, fault.id()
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
	b := fakerec.NewBuilder(sc, "message", "message_text")
	b.Dropped(first, fmt.Sprintf("the sim's log, which keeps the newest %d calls and %d MiB", MaxKept, MaxKeptBytes>>20))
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

func (rs *Routes) entry(method string, md metadata.MD, tls bool) *Entry {
	e := &Entry{
		Kind:     "call",
		At:       time.Now().UTC().Format(time.RFC3339Nano),
		Method:   method,
		TLS:      tls,
		Metadata: map[string][]string{},
		Message:  json.RawMessage("null"),
	}
	names := make([]string, 0, len(md))
	for name := range md {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		lower := strings.ToLower(name)
		for _, v := range md[name] {
			switch {
			case rs.redactMeta[lower]:
				v = Redacted
			case strings.HasSuffix(lower, "-bin"):
				v = base64.StdEncoding.EncodeToString([]byte(v))
			}
			e.Metadata[lower] = append(e.Metadata[lower], v)
			e.size += int64(len(lower) + len(v))
		}
	}
	return e
}

func (rs *Routes) keepMessage(e *Entry, rendered any) {
	for _, p := range rs.redactFields {
		rendered = redactPath(rendered, p)
	}
	b, err := json.Marshal(rendered)
	if err != nil {
		e.MessageInvalid = err.Error()
		return
	}
	if len(b) <= MaxMessageKept {
		e.Message = b
		e.size += 2 * int64(len(b))
		return
	}
	s := cutText(b, MaxMessageKept)
	e.MessageText, e.MessageTruncated, e.Truncated = &s, true, true
	e.size += int64(len(s))
}

func cutText(b []byte, limit int) string {
	if len(b) <= limit {
		return string(b)
	}
	end := limit
	for end > 0 && end > limit-utf8.UTFMax && !utf8.RuneStart(b[end]) {
		end--
	}
	return string(b[:end])
}
