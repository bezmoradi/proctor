package runner

import (
	"slices"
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
	emptied     chan struct{}
}

func NewQueue(first []SpecFile, units [][]SpecFile, last []SpecFile, instances int) *Queue {
	q := &Queue{First: first, Last: last, units: units, emptied: make(chan struct{})}
	if len(units) == 0 {
		close(q.emptied)
	}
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
	var out []SpecFile
	add := func(files []SpecFile) {
		for _, f := range files {
			if f.Round < 2 {
				out = append(out, f)
			}
		}
	}
	add(q.First)
	for _, u := range q.units {
		add(u)
	}
	add(q.Last)
	return out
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
	if q.next == len(q.units) {
		close(q.emptied)
	}
	return u, true
}

func (q *Queue) Emptied() <-chan struct{} { return q.emptied }

func (q *Queue) Left() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	left := 0
	for _, u := range q.units[q.next:] {
		for _, f := range u {
			left += scenarioCount(f)
		}
	}
	return left
}

func (q *Queue) AddInstance() { q.countPlaced(1) }

func (q *Queue) DropInstance() { q.countPlaced(-1) }

func (q *Queue) countPlaced(instances int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, f := range slices.Concat(q.First, q.Last) {
		q.total += instances * scenarioCount(f)
	}
}

func (q *Queue) Rest() []SpecFile {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []SpecFile
	for _, u := range q.units[q.next:] {
		out = append(out, u...)
	}
	if q.next < len(q.units) {
		q.next = len(q.units)
		close(q.emptied)
	}
	return out
}

func (q *Queue) start() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.started++
	return q.started
}

func (q *Queue) TakeBackStart() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.started--
}

func (q *Queue) Total() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.total
}
