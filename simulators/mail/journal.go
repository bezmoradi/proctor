package simmail

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

const (
	MaxKept        = 10000
	MaxKeptBytes   = 128 << 20
	MaxTextKept    = 256 << 10
	MaxAnswer      = 100
	MaxAnswerBytes = 12 << 20
	Redacted       = "[redacted]"
)

const (
	kindEmail   = "email"
	kindRefused = "refused"
	kindIMAP    = "imap"
)

type Email struct {
	Seq           uint64              `json:"seq"`
	At            string              `json:"at"`
	Session       uint64              `json:"session"`
	AuthUser      string              `json:"auth_user"`
	TLS           bool                `json:"tls"`
	EnvelopeFrom  string              `json:"envelope_from"`
	EnvelopeTo    []string            `json:"envelope_to"`
	From          []string            `json:"from"`
	To            []string            `json:"to"`
	Cc            []string            `json:"cc"`
	ReplyTo       []string            `json:"reply_to"`
	Subject       string              `json:"subject"`
	MessageID     string              `json:"message_id"`
	Date          string              `json:"date"`
	Text          *string             `json:"text"`
	HTML          *string             `json:"html"`
	Attachments   []Attachment        `json:"attachments"`
	Headers       map[string][]string `json:"headers"`
	Size          int                 `json:"size"`
	BodyTruncated bool                `json:"body_truncated"`
	Delivered     []string            `json:"delivered"`
}

type Refusal struct {
	Seq          uint64   `json:"seq"`
	At           string   `json:"at"`
	Session      uint64   `json:"session"`
	Stage        string   `json:"stage"`
	Code         int      `json:"code"`
	Text         string   `json:"text"`
	Fault        bool     `json:"fault"`
	AuthUser     string   `json:"auth_user"`
	TLS          bool     `json:"tls"`
	EnvelopeFrom string   `json:"envelope_from"`
	EnvelopeTo   []string `json:"envelope_to"`
	Subject      string   `json:"subject"`
}

type Command struct {
	Seq     uint64 `json:"seq"`
	At      string `json:"at"`
	Session uint64 `json:"session"`
	User    string `json:"user"`
	TLS     bool   `json:"tls"`
	Tag     string `json:"tag"`
	Command string `json:"command"`
	Args    string `json:"args"`
	Mailbox string `json:"mailbox"`
	Status  string `json:"status"`
	Text    string `json:"text"`
	Fault   bool   `json:"fault"`
}

type entry struct {
	kind    string
	seq     uint64
	email   *Email
	refusal *Refusal
	command *Command
	size    int64
}

type Journal struct {
	mu      sync.Mutex
	entries []*entry
	bytes   int64
	seq     uint64
	dropped uint64
}

func (j *Journal) add(e *entry) uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	e.seq = j.seq
	switch {
	case e.email != nil:
		e.email.Seq = j.seq
	case e.refusal != nil:
		e.refusal.Seq = j.seq
	case e.command != nil:
		e.command.Seq = j.seq
	}
	j.entries = append(j.entries, e)
	j.bytes += e.size
	drop := 0
	for len(j.entries)-drop > MaxKept || (j.bytes > MaxKeptBytes && len(j.entries)-drop > 1) {
		j.bytes -= j.entries[drop].size
		j.dropped = j.entries[drop].seq
		j.entries[drop] = nil
		drop++
	}
	if drop > 0 {
		j.entries = append([]*entry(nil), j.entries[drop:]...)
	}
	return e.seq
}

func (j *Journal) AddEmail(e *Email) uint64 {
	size := int64(e.Size)
	if e.Text != nil {
		size += int64(len(*e.Text))
	}
	if e.HTML != nil {
		size += int64(len(*e.HTML))
	}
	for k, vs := range e.Headers {
		for _, v := range vs {
			size += int64(len(k) + len(v))
		}
	}
	return j.add(&entry{kind: kindEmail, email: e, size: size / 2})
}

func (j *Journal) AddRefusal(r *Refusal) uint64 {
	return j.add(&entry{kind: kindRefused, refusal: r, size: int64(256 + len(r.Text) + len(r.Subject))})
}

func (j *Journal) AddCommand(c *Command) uint64 {
	return j.add(&entry{kind: kindIMAP, command: c, size: int64(256 + len(c.Args) + len(c.Text))})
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

type SentQuery struct {
	After          uint64
	To             string
	From           string
	SubjectMatches *regexp.Regexp
}

type SentAnswer struct {
	LastSeq      uint64            `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Recorded     int               `json:"recorded"`
	Emails       []json.RawMessage `json:"emails"`
	Refused      []json.RawMessage `json:"refused"`
}

func anyEqualFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func (q SentQuery) email(e *Email) bool {
	switch {
	case q.To != "" && !anyEqualFold(e.EnvelopeTo, q.To) && !anyEqualFold(e.To, q.To) && !anyEqualFold(e.Cc, q.To):
		return false
	case q.From != "" && !strings.EqualFold(e.EnvelopeFrom, q.From) && !anyEqualFold(e.From, q.From):
		return false
	case q.SubjectMatches != nil && !q.SubjectMatches.MatchString(e.Subject):
		return false
	}
	return true
}

func (q SentQuery) refusal(r *Refusal) bool {
	switch {
	case q.To != "" && !anyEqualFold(r.EnvelopeTo, q.To):
		return false
	case q.From != "" && !strings.EqualFold(r.EnvelopeFrom, q.From):
		return false
	case q.SubjectMatches != nil && !q.SubjectMatches.MatchString(r.Subject):
		return false
	}
	return true
}

func (j *Journal) snapshot(after uint64, kinds ...string) ([]*entry, uint64, uint64, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := []*entry{}
	recorded := 0
	for _, e := range j.entries {
		if !contains(kinds, e.kind) {
			continue
		}
		recorded++
		if e.seq > after {
			out = append(out, e)
		}
	}
	return out, j.seq, j.dropped + 1, recorded
}

func (j *Journal) Sent(q SentQuery) (SentAnswer, error) {
	entries, last, first, recorded := j.snapshot(q.After, kindEmail, kindRefused)
	a := SentAnswer{LastSeq: last, FirstKeptSeq: first, Recorded: recorded, Emails: []json.RawMessage{}, Refused: []json.RawMessage{}}
	size := 0
	for _, e := range entries {
		var v any
		switch {
		case e.email != nil && q.email(e.email):
			v = e.email
		case e.refusal != nil && q.refusal(e.refusal):
			v = e.refusal
		default:
			continue
		}
		a.Total++
		if a.More {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return SentAnswer{}, err
		}
		if len(a.Emails)+len(a.Refused) >= MaxAnswer || size+len(b) > MaxAnswerBytes {
			a.More = true
			continue
		}
		size += len(b)
		if e.email != nil {
			a.Emails = append(a.Emails, b)
		} else {
			a.Refused = append(a.Refused, b)
		}
	}
	return a, nil
}

type IMAPQuery struct {
	After   uint64
	User    string
	Command string
}

type IMAPAnswer struct {
	LastSeq      uint64            `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Recorded     int               `json:"recorded"`
	Commands     []json.RawMessage `json:"commands"`
}

func (j *Journal) IMAP(q IMAPQuery) (IMAPAnswer, error) {
	entries, last, first, recorded := j.snapshot(q.After, kindIMAP)
	a := IMAPAnswer{LastSeq: last, FirstKeptSeq: first, Recorded: recorded, Commands: []json.RawMessage{}}
	size := 0
	for _, e := range entries {
		c := e.command
		if q.User != "" && !strings.EqualFold(c.User, q.User) || q.Command != "" && strings.TrimPrefix(c.Command, "UID ") != q.Command {
			continue
		}
		a.Total++
		if a.More {
			continue
		}
		b, err := json.Marshal(c)
		if err != nil {
			return IMAPAnswer{}, err
		}
		if len(a.Commands) >= MaxAnswer || size+len(b) > MaxAnswerBytes {
			a.More = true
			continue
		}
		size += len(b)
		a.Commands = append(a.Commands, b)
	}
	return a, nil
}
