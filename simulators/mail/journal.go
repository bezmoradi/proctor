package simmail

import (
	"fmt"
	"sync"

	"github.com/bezmoradi/proctor/protocol/fakerec"
)

const (
	MaxKept      = 10000
	MaxKeptBytes = 128 << 20
	MaxTextKept  = 256 << 10
	Redacted     = "[redacted]"
)

const (
	kindEmail   = "email"
	kindRefused = "refusal"
	kindIMAP    = "imap"
)

type Email struct {
	Seq           uint64              `json:"seq"`
	Kind          string              `json:"kind"`
	Truncated     bool                `json:"truncated"`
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
	TextTruncated bool                `json:"text_truncated"`
	HTMLTruncated bool                `json:"html_truncated"`
	Delivered     []string            `json:"delivered"`
}

type Refusal struct {
	Seq          uint64   `json:"seq"`
	Kind         string   `json:"kind"`
	Truncated    bool     `json:"truncated"`
	At           string   `json:"at"`
	Session      uint64   `json:"session"`
	Stage        string   `json:"stage"`
	Code         int      `json:"code"`
	Text         string   `json:"text"`
	Fault        bool     `json:"fault"`
	FaultID      string   `json:"fault_id"`
	AuthUser     string   `json:"auth_user"`
	TLS          bool     `json:"tls"`
	EnvelopeFrom string   `json:"envelope_from"`
	EnvelopeTo   []string `json:"envelope_to"`
	Subject      string   `json:"subject"`
}

type Command struct {
	Seq       uint64 `json:"seq"`
	Kind      string `json:"kind"`
	Truncated bool   `json:"truncated"`
	At        string `json:"at"`
	Session   uint64 `json:"session"`
	User      string `json:"user"`
	TLS       bool   `json:"tls"`
	Tag       string `json:"tag"`
	Command   string `json:"command"`
	Args      string `json:"args"`
	Mailbox   string `json:"mailbox"`
	Status    string `json:"status"`
	Text      string `json:"text"`
	Fault     bool   `json:"fault"`
	FaultID   string `json:"fault_id"`
}

type entry struct {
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
		e.email.Seq, e.email.Kind = j.seq, kindEmail
		e.email.Truncated = e.email.TextTruncated || e.email.HTMLTruncated
		for _, a := range e.email.Attachments {
			e.email.Truncated = e.email.Truncated || a.TextTruncated
		}
	case e.refusal != nil:
		e.refusal.Seq, e.refusal.Kind = j.seq, kindRefused
	case e.command != nil:
		e.command.Seq, e.command.Kind = j.seq, kindIMAP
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
	return j.add(&entry{email: e, size: size / 2})
}

func (j *Journal) AddRefusal(r *Refusal) uint64 {
	return j.add(&entry{refusal: r, size: int64(256 + len(r.Text) + len(r.Subject))})
}

func (j *Journal) AddCommand(c *Command) uint64 {
	return j.add(&entry{command: c, size: int64(256 + len(c.Args) + len(c.Text))})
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

func (j *Journal) Received(sc fakerec.Scope) (fakerec.Answer, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	b := fakerec.NewBuilder(sc, "text", "html", "attachments")
	b.Dropped(j.dropped+1, fmt.Sprintf("the sim's log, which keeps the newest %d records and %d MiB", MaxKept, MaxKeptBytes>>20))
	for _, e := range j.entries {
		if e.seq <= sc.After {
			continue
		}
		var v any
		switch {
		case e.email != nil:
			v = e.email
		case e.refusal != nil:
			v = e.refusal
		default:
			v = e.command
		}
		rec, err := fakerec.ToRecord(v)
		if err != nil {
			return fakerec.Answer{}, err
		}
		if err := b.Add(e.seq, rec); err != nil {
			return fakerec.Answer{}, err
		}
	}
	return b.Finish(j.seq, 0), nil
}

var addressFields = []string{"envelope_from", "envelope_to", "from", "to", "cc", "reply_to"}
