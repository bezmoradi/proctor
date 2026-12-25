package simws

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"sort"
	"sync"
	"time"

	"proctor/simulators/simexpiry"
	"proctor/simulators/simyaml"
)

const (
	MinTTL     = time.Second
	MaxTTL     = time.Hour
	DefaultTTL = 10 * time.Minute
	maxScript  = 1 << 20
)

type Script struct {
	ID        string
	Route     string
	Expires   time.Time
	Behaviour Behaviour
}

type ScriptInfo struct {
	ID        string `json:"id"`
	Route     string `json:"route"`
	ExpiresAt string `json:"expires_at"`
}

func (s *Script) info() ScriptInfo {
	return ScriptInfo{ID: s.ID, Route: s.Route, ExpiresAt: s.Expires.UTC().Format(time.RFC3339Nano)}
}

type Scripts struct {
	mu      sync.Mutex
	active  map[string]*Script
	expired simexpiry.Log
}

func (ss *Scripts) purge(now time.Time) {
	for id, s := range ss.active {
		if !now.Before(s.Expires) {
			ss.expired.Note(id, s.Expires)
			delete(ss.active, id)
		}
	}
}

func (ss *Scripts) add(route string, b Behaviour, ttl time.Duration) (*Script, *Script) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	now := time.Now()
	ss.purge(now)
	if ss.active == nil {
		ss.active = map[string]*Script{}
	}
	for _, s := range ss.active {
		if s.Route == route {
			return nil, s
		}
	}
	s := &Script{ID: newID(), Route: route, Expires: now.Add(ttl), Behaviour: b}
	ss.active[s.ID] = s
	return s, nil
}

func (ss *Scripts) lookup(route string) *Script {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.purge(time.Now())
	for _, s := range ss.active {
		if s.Route == route {
			return s
		}
	}
	return nil
}

func (ss *Scripts) remove(id string) (removed bool, expired simexpiry.Log) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.purge(time.Now())
	_, removed = ss.active[id]
	delete(ss.active, id)
	return removed, maps.Clone(ss.expired)
}

func (ss *Scripts) list() []ScriptInfo {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.purge(time.Now())
	out := make([]ScriptInfo, 0, len(ss.active))
	for _, s := range ss.active {
		out = append(out, s.info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (ss *Scripts) reset() {
	ss.mu.Lock()
	ss.active, ss.expired = nil, nil
	ss.mu.Unlock()
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "s" + hex.EncodeToString(b)
}

func ParseScript(body []byte) (string, time.Duration, Behaviour, *simyaml.SpecError) {
	var b Behaviour
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", 0, b, simyaml.ErrAt(nil, "the script is not JSON: %v", err)
	}
	if _, err := dec.Token(); err == nil {
		return "", 0, b, simyaml.ErrAt(nil, "trailing data after the script")
	}
	m, err := simyaml.Object(v, nil, "the script", append([]string{"route", "ttl_ms"}, BehaviourKeys...)...)
	if err != nil {
		return "", 0, b, err
	}
	route, ok := m["route"].(string)
	if !ok || !idRE.MatchString(route) {
		return "", 0, b, simyaml.ErrAt(simyaml.Path{"route"}, "route must be a route id from the route file")
	}
	ttl := DefaultTTL
	if tv, ok := m["ttl_ms"]; ok {
		n, err := simyaml.Whole(tv, simyaml.Path{"ttl_ms"}, "ttl_ms", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
		if err != nil {
			return "", 0, b, err
		}
		ttl = time.Duration(n) * time.Millisecond
	}
	delete(m, "route")
	delete(m, "ttl_ms")
	b, err = ParseBehaviour(m, nil)
	return route, ttl, b, err
}
