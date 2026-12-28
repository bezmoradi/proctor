package runner

import (
	"sync"

	"proctor/internal/model"
)

type Queue struct {
	mu          sync.Mutex
	First, Last []SpecFile
	units       [][]SpecFile
	next        int
	started     int
	total       int
	gather      sync.Once
	used        *usage
}

func NewQueue(first []SpecFile, units [][]SpecFile, last []SpecFile, instances int) *Queue {
	q := &Queue{First: first, Last: last, units: units}
	for _, f := range first {
		q.total += instances * scenarioCount(f)
	}
	for _, f := range last {
		q.total += instances * scenarioCount(f)
	}
	for _, u := range units {
		for _, f := range u {
			q.total += scenarioCount(f)
		}
	}
	return q
}

func scenarioCount(f SpecFile) int {
	if f.Spec == nil {
		return 0
	}
	return len(f.Spec.Scenarios)
}

func (q *Queue) Files() []SpecFile {
	out := append([]SpecFile{}, q.First...)
	for _, u := range q.units {
		out = append(out, u...)
	}
	return append(out, q.Last...)
}

func (q *Queue) usage(cfg *model.Config) *usage {
	q.gather.Do(func() { q.used = usageOf(cfg, q.Files()) })
	return q.used
}

func (q *Queue) take() ([]SpecFile, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.next >= len(q.units) {
		return nil, false
	}
	u := q.units[q.next]
	q.next++
	return u, true
}

func (q *Queue) Rest() []SpecFile {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []SpecFile
	for _, u := range q.units[q.next:] {
		out = append(out, u...)
	}
	q.next = len(q.units)
	return out
}

func (q *Queue) start() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.started++
	return q.started
}

func (q *Queue) Total() int { return q.total }
