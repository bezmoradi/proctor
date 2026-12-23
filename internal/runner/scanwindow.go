package runner

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"proctor/internal/expr"
)

var windows atomic.Uint64

var arrivalNames = []string{"at", "received_at"}

var recordIndex = regexp.MustCompile(`\[[0-9]+\]`)

type partKey [sha256.Size]byte

type scanMemory struct {
	mu   sync.Mutex
	seen map[partKey]uint64
}

type SharedScans struct {
	mu    sync.Mutex
	hosts map[string]*scanMemory
	lines []partKey
}

func NewSharedScans() *SharedScans { return &SharedScans{hosts: map[string]*scanMemory{}} }

func (s *SharedScans) of(host string) *scanMemory {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts[host] == nil {
		s.hosts[host] = &scanMemory{}
	}
	return s.hosts[host]
}

func (s *SharedScans) readEarlier(lines []partKey) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for n < len(lines) && n < len(s.lines) && lines[n] == s.lines[n] {
		n++
	}
	s.lines = lines
	return n
}

func (h *host) scannedEarlier(window uint64, fact any, at string, v any) bool {
	if window == 0 {
		return false
	}
	key, dated, ok := recordPart(fact, at, v)
	switch {
	case !ok:
		return false
	case dated && h.shared != nil:
		return h.shared.earlier(window, key)
	}
	return h.scans.earlier(window, key)
}

func (m *scanMemory) earlier(window uint64, key partKey) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, seen := m.seen[key]; seen {
		return w != window
	}
	if m.seen == nil {
		m.seen = map[partKey]uint64{}
	}
	m.seen[key] = window
	return false
}

func recordPart(fact any, at string, v any) (key partKey, dated, ok bool) {
	loc := recordIndex.FindStringIndex(at)
	if loc == nil {
		return key, false, false
	}
	path, err := expr.ParsePath(at[:loc[1]])
	if err != nil {
		return key, false, false
	}
	record, _ := path.Select(fact)
	m, isMap := record.(map[string]any)
	seq, isNumber := m[seqName].(json.Number)
	if !isMap || !isNumber {
		return key, false, false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return key, false, false
	}
	arrived := ""
	for _, name := range arrivalNames {
		if at, isText := m[name].(string); isText {
			arrived = at
		}
	}
	return sha256.Sum256([]byte(seq.String() + "\x00" + arrived + "\x00" + at[loc[1]:] + "\x00" + string(b))), arrived != "", true
}

func sameMessage(leaks []leak) []leak {
	out := leaks[:0:0]
	for _, l := range leaks {
		if base, isText := strings.CutSuffix(l.path, ".text"); isText && heldUnder(leaks, base+".json", l.what) {
			continue
		}
		out = append(out, l)
	}
	return out
}

func heldUnder(leaks []leak, root, what string) bool {
	for _, l := range leaks {
		if l.what == what && (l.path == root || strings.HasPrefix(l.path, root+".") || strings.HasPrefix(l.path, root+"[")) {
			return true
		}
	}
	return false
}
