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

var recordIndex = regexp.MustCompile(`\[[0-9]+\]`)

type scanMemory struct {
	mu   sync.Mutex
	seen map[[sha256.Size]byte]uint64
}

func (m *scanMemory) earlier(window uint64, fact any, at string, v any) bool {
	if window == 0 {
		return false
	}
	key, ok := recordPart(fact, at, v)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, seen := m.seen[key]; seen {
		return w != window
	}
	if m.seen == nil {
		m.seen = map[[sha256.Size]byte]uint64{}
	}
	m.seen[key] = window
	return false
}

func recordPart(fact any, at string, v any) ([sha256.Size]byte, bool) {
	loc := recordIndex.FindStringIndex(at)
	if loc == nil {
		return [sha256.Size]byte{}, false
	}
	path, err := expr.ParsePath(at[:loc[1]])
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	record, _ := path.Select(fact)
	m, isMap := record.(map[string]any)
	seq, isNumber := m[seqName].(json.Number)
	if !isMap || !isNumber {
		return [sha256.Size]byte{}, false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(seq.String() + "\x00" + at[loc[1]:] + "\x00" + string(b))), true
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
