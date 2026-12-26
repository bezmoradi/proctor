package simmail

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"proctor/simulators/simexpiry"
)

const (
	MinFaultTTL   = time.Second
	MaxFaultTTL   = time.Hour
	MaxFaultTimes = 10000
	MaxFaultText  = 400
)

var SMTPStages = []string{"connect", "auth", "mail", "rcpt", "data"}

var IMAPCommands = []string{"APPEND", "AUTHENTICATE", "CAPABILITY", "CHECK", "CLOSE", "CONNECT", "COPY", "CREATE", "DELETE", "ENABLE", "EXAMINE", "EXPUNGE", "FETCH", "ID", "IDLE", "LIST", "LOGIN", "LOGOUT", "LSUB", "MOVE", "NAMESPACE", "NOOP", "RENAME", "SEARCH", "SELECT", "STARTTLS", "STATUS", "STORE", "SUBSCRIBE", "UNSELECT", "UNSUBSCRIBE"}

var IMAPAnswers = []string{"BAD", "BYE", "NO"}

type Fault struct {
	ID       string
	Protocol string
	Stage    string
	Code     int
	Answer   string
	Text     string
	Times    int
	Used     int
	Expires  time.Time
}

func (f *Fault) Target() string {
	if f.Protocol == "imap" {
		return "imap/commands/" + f.Stage
	}
	return "smtp/" + f.Stage
}

func (f *Fault) id() string {
	if f == nil {
		return ""
	}
	return f.ID
}

func (f *Fault) Info() map[string]any {
	m := map[string]any{"id": f.ID, "protocol": f.Protocol, "target": f.Target(), "text": f.Text, "used": f.Used, "expires_at": f.Expires.UTC().Format(time.RFC3339)}
	if f.Protocol == "smtp" {
		m["stage"], m["code"] = f.Stage, f.Code
	} else {
		m["command"], m["answer"] = f.Stage, f.Answer
	}
	if f.Times > 0 {
		m["times"] = f.Times
	}
	return m
}

func (f *Fault) describe() string {
	what := ""
	if f.Protocol == "smtp" {
		what = fmt.Sprintf("SMTP %s answered %d %s", f.Stage, f.Code, f.Text)
	} else {
		what = fmt.Sprintf("IMAP %s answered %s %s", f.Stage, f.Answer, f.Text)
	}
	if f.Times > 0 {
		what += fmt.Sprintf(", %d times", f.Times)
	}
	return what
}

type Faults struct {
	mu      sync.Mutex
	list    map[string]*Fault
	expired simexpiry.Log
}

type faultRequest struct {
	Protocol string `json:"protocol"`
	Stage    string `json:"stage"`
	Code     int    `json:"code"`
	Command  string `json:"command"`
	Answer   string `json:"answer"`
	Text     string `json:"text"`
	Times    int    `json:"times"`
	TTLMS    int64  `json:"ttl_ms"`
}

func ParseFault(b []byte, now time.Time) (*Fault, error) {
	var r faultRequest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("the fault must be a JSON object with protocol, then stage and code (smtp) or command and answer (imap), text, times and ttl_ms: %v", err)
	}
	switch {
	case r.TTLMS < MinFaultTTL.Milliseconds() || r.TTLMS > MaxFaultTTL.Milliseconds():
		return nil, fmt.Errorf("ttl_ms %d must be from 1000 (1s) to 3600000 (1h)", r.TTLMS)
	case r.Times < 0 || r.Times > MaxFaultTimes:
		return nil, fmt.Errorf("times %d must be from 1 to %d", r.Times, MaxFaultTimes)
	case len(r.Text) > MaxFaultText:
		return nil, fmt.Errorf("text is longer than %d bytes", MaxFaultText)
	case strings.ContainsAny(r.Text, "\r\n"):
		return nil, fmt.Errorf("text holds a line break")
	}
	for _, c := range r.Text {
		if c < 0x20 || c == 0x7f {
			return nil, fmt.Errorf("text holds a control character")
		}
	}
	tag := make([]byte, 8)
	_, _ = rand.Read(tag)
	f := &Fault{ID: "fault-" + hex.EncodeToString(tag), Protocol: r.Protocol, Text: r.Text, Times: r.Times, Expires: now.Add(time.Duration(r.TTLMS) * time.Millisecond)}
	switch r.Protocol {
	case "smtp":
		switch {
		case r.Command != "" || r.Answer != "":
			return nil, fmt.Errorf("an smtp fault takes stage and code, not command or answer")
		case !slices.Contains(SMTPStages, r.Stage):
			return nil, fmt.Errorf("stage %q is not one of %s", r.Stage, strings.Join(SMTPStages, ", "))
		case r.Code < 400 || r.Code > 599:
			return nil, fmt.Errorf("code %d must be from 400 to 599, a refusal", r.Code)
		}
		f.Stage, f.Code = r.Stage, r.Code
		if f.Text == "" {
			f.Text = defaultSMTPText(r.Code)
		}
	case "imap":
		cmd := strings.ToUpper(r.Command)
		switch {
		case r.Stage != "" || r.Code != 0:
			return nil, fmt.Errorf("an imap fault takes command and answer, not stage or code")
		case !slices.Contains(IMAPCommands, cmd):
			return nil, fmt.Errorf("command %q is not one of %s", r.Command, strings.Join(IMAPCommands, ", "))
		case !slices.Contains(IMAPAnswers, r.Answer):
			return nil, fmt.Errorf("answer %q is not one of NO, BAD and BYE", r.Answer)
		case cmd == "CONNECT" && r.Answer != "BYE":
			return nil, fmt.Errorf("a CONNECT fault refuses the connection in its greeting, so its answer is BYE")
		}
		f.Stage, f.Answer = cmd, r.Answer
		if f.Text == "" {
			f.Text = SimName + " refused " + cmd + " (fault)"
		}
	default:
		return nil, fmt.Errorf("protocol %q is neither smtp nor imap", r.Protocol)
	}
	return f, nil
}

func defaultSMTPText(code int) string {
	if code < 500 {
		return "4.3.0 " + SimName + " refused this for now (fault)"
	}
	return "5.7.0 " + SimName + " refused this (fault)"
}

func (fs *Faults) Add(f *Fault, now time.Time) *Fault {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.expireLocked(now)
	if fs.list == nil {
		fs.list = map[string]*Fault{}
	}
	for _, o := range fs.list {
		if o.Target() == f.Target() {
			return o
		}
	}
	fs.list[f.ID] = f
	return nil
}

func (fs *Faults) expireLocked(now time.Time) {
	for id, f := range fs.list {
		if !now.Before(f.Expires) {
			fs.expired.Note(id, f.Expires)
			delete(fs.list, id)
		}
	}
}

func (fs *Faults) Take(protocol, stage string, now time.Time) *Fault {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.expireLocked(now)
	for id, f := range fs.list {
		if f.Protocol != protocol || f.Stage != stage {
			continue
		}
		f.Used++
		c := *f
		if f.Times > 0 && f.Used >= f.Times {
			delete(fs.list, id)
		}
		return &c
	}
	return nil
}

func (fs *Faults) Remove(id string, now time.Time) (removed bool, expired simexpiry.Log) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.expireLocked(now)
	_, removed = fs.list[id]
	delete(fs.list, id)
	return removed, maps.Clone(fs.expired)
}

func (fs *Faults) List(now time.Time) []map[string]any {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.expireLocked(now)
	ids := make([]string, 0, len(fs.list))
	for id := range fs.list {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []map[string]any{}
	for _, id := range ids {
		out = append(out, fs.list[id].Info())
	}
	return out
}

func (fs *Faults) Reset() {
	fs.mu.Lock()
	fs.list, fs.expired = nil, nil
	fs.mu.Unlock()
}
