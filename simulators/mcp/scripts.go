package simmcp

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

var ScriptKeys = []string{"server", "ttl_ms", "tool_sets", "on_initialized", "on_message", "push"}

type Script struct {
	ID        string
	Server    string
	Expires   time.Time
	Behaviour Behaviour
	Push      []Action
}

type ScriptInfo struct {
	ID        string `json:"id"`
	Server    string `json:"server"`
	ExpiresAt string `json:"expires_at"`
}

func (s *Script) info() ScriptInfo {
	return ScriptInfo{ID: s.ID, Server: s.Server, ExpiresAt: s.Expires.UTC().Format(time.RFC3339Nano)}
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

func (ss *Scripts) add(sc *Script) *Script {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	now := time.Now()
	ss.purge(now)
	if ss.active == nil {
		ss.active = map[string]*Script{}
	}
	for _, s := range ss.active {
		if s.Server == sc.Server {
			return s
		}
	}
	sc.ID = newID("s")
	ss.active[sc.ID] = sc
	return nil
}

func (ss *Scripts) lookup(server string) *Script {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.purge(time.Now())
	for _, s := range ss.active {
		if s.Server == server {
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

func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func merge(file Behaviour, sc Behaviour, has map[string]bool) Behaviour {
	out := file
	if has["tool_sets"] {
		out.ToolSets = sc.ToolSets
	}
	if has["on_initialized"] {
		out.OnInitialized = sc.OnInitialized
	}
	if has["on_message"] {
		out.OnMessage = sc.OnMessage
	}
	return out
}

func ParseScript(body []byte, f *File) (*Script, time.Duration, int, *simyaml.SpecError) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, 0, 400, simyaml.ErrAt(nil, "the script is not JSON: %v", err)
	}
	if _, err := dec.Token(); err == nil {
		return nil, 0, 400, simyaml.ErrAt(nil, "trailing data after the script")
	}
	m, err := simyaml.Object(v, nil, "the script", ScriptKeys...)
	if err != nil {
		return nil, 0, 400, err
	}
	id, ok := m["server"].(string)
	if !ok || !idRE.MatchString(id) {
		return nil, 0, 400, simyaml.ErrAt(simyaml.Path{"server"}, "server must be a server id from the sim's file")
	}
	srv := f.Server(id)
	if srv == nil {
		return nil, 0, 404, simyaml.ErrAt(simyaml.Path{"server"}, "server %q is not in the sim's file (sha256 %s), so no session can reach it; its servers are %s", id, f.SHA256, f.ids())
	}
	ttl := DefaultTTL
	if tv, ok := m["ttl_ms"]; ok {
		n, err := simyaml.Whole(tv, simyaml.Path{"ttl_ms"}, "ttl_ms", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
		if err != nil {
			return nil, 0, 400, err
		}
		ttl = time.Duration(n) * time.Millisecond
	}
	has := map[string]bool{}
	for _, k := range []string{"tool_sets", "on_initialized", "on_message"} {
		_, has[k] = m[k]
	}
	_, hasPush := m["push"]
	if !has["tool_sets"] && !has["on_initialized"] && !has["on_message"] && !hasPush {
		return nil, 0, 400, simyaml.ErrAt(nil, "the script changes nothing; give tool_sets, on_initialized, on_message or push")
	}
	b, err := parseBehaviour(m, nil, srv.Path != "", srv.ToolSets)
	if err != nil {
		return nil, 0, 400, err
	}
	sc := &Script{Server: id, Behaviour: merge(srv.Behaviour, b, has)}
	if hasPush {
		acts, err := parseActions(m["push"], simyaml.Path{"push"}, actionContext{http: srv.Path != ""})
		if err != nil {
			return nil, 0, 400, err
		}
		if err := checkSwitches(acts, simyaml.Path{"push"}, sc.Behaviour.ToolSets); err != nil {
			return nil, 0, 400, err
		}
		sc.Push = acts
	}
	return sc, ttl, 0, nil
}
