package simgrpc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/simulators/simexpiry"
)

const (
	AllMethods  = "*"
	MaxTimes    = 10000
	MinTTL      = time.Second
	MaxTTL      = time.Hour
	DefaultTTL  = 10 * time.Minute
	MaxFaultMsg = 4096
)

type FaultSpec struct {
	Method  string `json:"method"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	DelayMS int64  `json:"delay_ms,omitempty"`
	Times   int    `json:"times,omitempty"`
	TTLMS   int64  `json:"ttl_ms,omitempty"`
}

type Fault struct {
	ID        string
	Spec      FaultSpec
	Remaining int
	Expires   time.Time
}

type FaultInfo struct {
	ID        string `json:"id"`
	Method    string `json:"method"`
	ExpiresAt string `json:"expires_at"`
	Code      string `json:"code,omitempty"`
	DelayMS   int64  `json:"delay_ms,omitempty"`
	Times     int    `json:"times,omitempty"`
	Remaining *int   `json:"remaining,omitempty"`
}

func (f *Fault) id() string {
	if f == nil {
		return ""
	}
	return f.ID
}

func (f *Fault) info() FaultInfo {
	i := FaultInfo{ID: f.ID, Method: f.Spec.Method, ExpiresAt: f.Expires.UTC().Format(time.RFC3339Nano), Code: f.Spec.Code, DelayMS: f.Spec.DelayMS, Times: f.Spec.Times}
	if f.Spec.Times > 0 {
		left := f.Remaining
		i.Remaining = &left
	}
	return i
}

func (f *Fault) describe() string {
	if f.Spec.Code != "" {
		if f.Spec.DelayMS > 0 {
			return fmt.Sprintf("fault %s after %s", f.Spec.Code, duration.Format(time.Duration(f.Spec.DelayMS)*time.Millisecond))
		}
		return "fault " + f.Spec.Code
	}
	return "fault delay " + duration.Format(time.Duration(f.Spec.DelayMS)*time.Millisecond)
}

type Faults struct {
	mu      sync.Mutex
	active  map[string]*Fault
	expired simexpiry.Log
}

func (s FaultSpec) check() error {
	switch {
	case s.Method == "":
		return fmt.Errorf("method is required: a method such as payments.v1.Payments/Charge, or %q", AllMethods)
	case s.Code == "OK":
		return fmt.Errorf("code OK is a success, not a fault; give a delay alone for a slow but normal answer")
	case s.Code != "" && !knownCode(s.Code):
		return fmt.Errorf("code %q must be one of %s", s.Code, codeList())
	case s.Code == "" && s.Message != "":
		return fmt.Errorf("message is the status message of the fault's code, so it needs a code")
	case len(s.Message) > MaxFaultMsg:
		return fmt.Errorf("message is longer than %d bytes", MaxFaultMsg)
	case s.DelayMS < 0 || s.DelayMS > 0 && (time.Duration(s.DelayMS)*time.Millisecond < MinDelay || time.Duration(s.DelayMS)*time.Millisecond > MaxDelay):
		return fmt.Errorf("delay_ms must be from 1 to %d", MaxDelay.Milliseconds())
	case s.Code == "" && s.DelayMS == 0:
		return fmt.Errorf("give code, delay_ms or both")
	case s.Times < 0 || s.Times > MaxTimes:
		return fmt.Errorf("times must be from 1 to %d, or left out for no limit", MaxTimes)
	case s.TTLMS < 0 || s.TTLMS > 0 && (time.Duration(s.TTLMS)*time.Millisecond < MinTTL || time.Duration(s.TTLMS)*time.Millisecond > MaxTTL):
		return fmt.Errorf("ttl_ms must be from %d to %d", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
	}
	return nil
}

func knownCode(name string) bool {
	_, ok := CodeNames[name]
	return ok
}

func (fs *Faults) purge(now time.Time) {
	for id, f := range fs.active {
		if !now.Before(f.Expires) {
			fs.expired.Note(id, f.Expires)
			delete(fs.active, id)
		}
	}
}

func (fs *Faults) add(s FaultSpec) (*Fault, *Fault) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	now := time.Now()
	fs.purge(now)
	for _, f := range fs.sorted() {
		if f.Spec.Method == s.Method || f.Spec.Method == AllMethods || s.Method == AllMethods {
			c := *f
			return nil, &c
		}
	}
	ttl := DefaultTTL
	if s.TTLMS > 0 {
		ttl = time.Duration(s.TTLMS) * time.Millisecond
	}
	f := &Fault{ID: newID(), Spec: s, Remaining: s.Times, Expires: now.Add(ttl)}
	if fs.active == nil {
		fs.active = map[string]*Fault{}
	}
	fs.active[f.ID] = f
	c := *f
	return &c, nil
}

func (fs *Faults) take(method string) *Fault {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.purge(time.Now())
	for _, f := range fs.sorted() {
		if f.Spec.Method != AllMethods && f.Spec.Method != method {
			continue
		}
		if f.Spec.Times > 0 {
			f.Remaining--
			if f.Remaining <= 0 {
				delete(fs.active, f.ID)
			}
		}
		c := *f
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
