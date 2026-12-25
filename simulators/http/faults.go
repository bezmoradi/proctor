package simhttp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/simulators/simexpiry"
)

const (
	AllRoutes  = "*"
	MaxTimes   = 10000
	MinTTL     = time.Second
	MaxTTL     = time.Hour
	DefaultTTL = 10 * time.Minute

	MinFaultStatus = 400
	ThenKeep       = "keep"
	ThenRoute      = "route"
)

type FaultSpec struct {
	Route   string            `json:"route"`
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	JSON    json.RawMessage   `json:"json,omitempty"`
	Text    *string           `json:"text,omitempty"`
	DelayMS int64             `json:"delay_ms,omitempty"`
	Reset   bool              `json:"reset,omitempty"`
	Times   int               `json:"times,omitempty"`
	TTLMS   int64             `json:"ttl_ms,omitempty"`
	Answers []AnswerSpec      `json:"answers,omitempty"`
	Then    string            `json:"then,omitempty"`
}

type Fault struct {
	ID        string
	Spec      FaultSpec
	Remaining int
	Expires   time.Time
	answers   []*Route
	Answer    *Route
	AnswerNo  int
}

type FaultInfo struct {
	ID        string `json:"id"`
	Route     string `json:"route"`
	ExpiresAt string `json:"expires_at"`
	Status    int    `json:"status,omitempty"`
	Reset     bool   `json:"reset,omitempty"`
	DelayMS   int64  `json:"delay_ms,omitempty"`
	Times     int    `json:"times,omitempty"`
	Answers   int    `json:"answers,omitempty"`
	Then      string `json:"then,omitempty"`
	Remaining *int   `json:"remaining,omitempty"`
}

func (f *Fault) id() string {
	if f == nil {
		return ""
	}
	return f.ID
}

func (f *Fault) info() FaultInfo {
	i := FaultInfo{ID: f.ID, Route: f.Spec.Route, ExpiresAt: f.Expires.UTC().Format(time.RFC3339Nano), Status: f.Spec.Status, Reset: f.Spec.Reset, DelayMS: f.Spec.DelayMS, Times: f.Spec.Times, Answers: len(f.Spec.Answers), Then: f.Spec.Then}
	if f.Spec.Times > 0 || len(f.Spec.Answers) > 0 {
		left := f.Remaining
		i.Remaining = &left
	}
	return i
}

func (f *Fault) describe() string {
	switch {
	case f.Answer != nil:
		return fmt.Sprintf("answer %d of %d", f.AnswerNo, len(f.Spec.Answers))
	case len(f.Spec.Answers) > 0:
		return fmt.Sprintf("%d answers", len(f.Spec.Answers))
	case f.Spec.Reset:
		return "fault reset"
	case f.Spec.Status > 0:
		return fmt.Sprintf("fault %d", f.Spec.Status)
	}
	return "fault delay " + duration.Format(time.Duration(f.Spec.DelayMS)*time.Millisecond)
}

type Faults struct {
	mu      sync.Mutex
	active  map[string]*Fault
	expired simexpiry.Log
}

func (s FaultSpec) check() error {
	if s.Answers != nil {
		switch {
		case s.Route == "" || s.Route == AllRoutes:
			return fmt.Errorf("answers take a route id: they replace one route's answer")
		case s.Reset || s.Status != 0 || s.Headers != nil || s.JSON != nil || s.Text != nil || s.DelayMS != 0 || s.Times != 0:
			return fmt.Errorf("answers come alone, each with its own status, headers, body and delay_ms; they can't come with reset, status, headers, json, text, delay_ms or times")
		case s.Then != "" && s.Then != ThenKeep && s.Then != ThenRoute:
			return fmt.Errorf("then must be %s (the last answer repeats until the answers are deleted or expire) or %s (the route answers again, the default)", ThenKeep, ThenRoute)
		case len(s.Answers) == 0 || len(s.Answers) > MaxAnswers:
			return fmt.Errorf("answers must list 1 to %d answers", MaxAnswers)
		case s.TTLMS < 0 || s.TTLMS > 0 && (time.Duration(s.TTLMS)*time.Millisecond < MinTTL || time.Duration(s.TTLMS)*time.Millisecond > MaxTTL):
			return fmt.Errorf("ttl_ms must be from %d to %d", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
		}
		return nil
	}
	switch {
	case s.Then != "":
		return fmt.Errorf("then goes with answers, which a fault doesn't have")
	case s.Route == "":
		return fmt.Errorf("route is required: a route id or %q", AllRoutes)
	case s.Reset && (s.Status != 0 || s.Headers != nil || s.JSON != nil || s.Text != nil):
		return fmt.Errorf("reset sends no answer, so it can't come with status, headers, json or text")
	case s.Status == 0 && (s.Headers != nil || s.JSON != nil || s.Text != nil):
		return fmt.Errorf("headers, json and text need a status")
	case s.Status != 0 && (s.Status < MinFaultStatus || s.Status > 599):
		return fmt.Errorf("status %d isn't a fault: a fault's status is from %d to 599; to answer with another successful answer, give answers instead", s.Status, MinFaultStatus)
	case s.JSON != nil && s.Text != nil:
		return fmt.Errorf("give json or text, not both")
	case s.DelayMS < 0 || s.DelayMS > 0 && (time.Duration(s.DelayMS)*time.Millisecond < MinDelay || time.Duration(s.DelayMS)*time.Millisecond > MaxDelay):
		return fmt.Errorf("delay_ms must be from 1 to %d", MaxDelay.Milliseconds())
	case !s.Reset && s.Status == 0 && s.DelayMS == 0:
		return fmt.Errorf("give status, reset, delay_ms or answers")
	case s.Times < 0 || s.Times > MaxTimes:
		return fmt.Errorf("times must be from 1 to %d, or left out for no limit", MaxTimes)
	case s.TTLMS < 0 || s.TTLMS > 0 && (time.Duration(s.TTLMS)*time.Millisecond < MinTTL || time.Duration(s.TTLMS)*time.Millisecond > MaxTTL):
		return fmt.Errorf("ttl_ms must be from %d to %d", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
	}
	if s.JSON != nil && !json.Valid(s.JSON) {
		return fmt.Errorf("json is not valid JSON")
	}
	for name, v := range s.Headers {
		lower := strings.ToLower(name)
		switch {
		case !headerNameRE.MatchString(name):
			return fmt.Errorf("headers: %q is not a header name", name)
		case forbiddenResponseHeaders[lower]:
			return fmt.Errorf("headers can't set %s; the sim sets it", name)
		case strings.ContainsAny(v, "\r\n"):
			return fmt.Errorf("headers.%s holds a line break", name)
		}
	}
	return nil
}

func (fs *Faults) purge(now time.Time) {
	for id, f := range fs.active {
		if !now.Before(f.Expires) {
			fs.expired.Note(id, f.Expires)
			delete(fs.active, id)
		}
	}
}

func (fs *Faults) add(s FaultSpec, answers []*Route) (*Fault, *Fault) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	now := time.Now()
	fs.purge(now)
	for _, f := range fs.sorted() {
		if f.Spec.Route == s.Route || f.Spec.Route == AllRoutes || s.Route == AllRoutes {
			c := *f
			return nil, &c
		}
	}
	ttl := DefaultTTL
	if s.TTLMS > 0 {
		ttl = time.Duration(s.TTLMS) * time.Millisecond
	}
	f := &Fault{ID: newID(), Spec: s, Remaining: s.Times, Expires: now.Add(ttl), answers: answers}
	if len(answers) > 0 {
		f.Remaining = len(answers)
	}
	if fs.active == nil {
		fs.active = map[string]*Fault{}
	}
	fs.active[f.ID] = f
	c := *f
	return &c, nil
}

func (fs *Faults) take(route string) *Fault {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.purge(time.Now())
	for _, f := range fs.sorted() {
		if f.Spec.Route != AllRoutes && (route == "" || f.Spec.Route != route) {
			continue
		}
		c := *f
		if len(f.answers) > 0 {
			c.AnswerNo = len(f.answers) - f.Remaining + 1
			c.Answer = f.answers[c.AnswerNo-1]
		}
		if len(f.answers) > 0 && f.Spec.Then == ThenKeep && f.Remaining <= 1 {
			c.Remaining = f.Remaining
			return &c
		}
		if f.Spec.Times > 0 || len(f.answers) > 0 {
			f.Remaining--
			c.Remaining = f.Remaining
			if f.Remaining <= 0 {
				delete(fs.active, f.ID)
			}
		}
		return &c
	}
	return nil
}

func (fs *Faults) remove(id string) (removed bool, expired simexpiry.Log) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.purge(time.Now())
	_, removed = fs.active[id]
	delete(fs.active, id)
	return removed, maps.Clone(fs.expired)
}

func (fs *Faults) list() []FaultInfo {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.purge(time.Now())
	out := []FaultInfo{}
	for _, f := range fs.sorted() {
		out = append(out, f.info())
	}
	return out
}

func (fs *Faults) reset() {
	fs.mu.Lock()
	fs.active, fs.expired = nil, nil
	fs.mu.Unlock()
}

func (fs *Faults) sorted() []*Fault {
	out := make([]*Fault, 0, len(fs.active))
	for _, f := range fs.active {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "f" + hex.EncodeToString(b)
}
