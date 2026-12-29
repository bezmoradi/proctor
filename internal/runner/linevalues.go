package runner

import (
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/redact"
)

type lineValues struct {
	texts  []string
	middle map[string][]int
	firsts []int
	lasts  []valueEnd
	added  map[string]int
	whats  map[int]string
}

type valueEnd struct {
	first, last int
}

type lineRun struct {
	start, bytes int
	fromFirst    bool
}

type wholeValue struct {
	start int
	what  string
}

func oneLineBreak(v string) string {
	return strings.ReplaceAll(strings.Trim(v, "\r\n"), "\r\n", "\n")
}

func (l *lineValues) add(v string) (first int, ok bool) {
	if !strings.Contains(v, "\n") {
		return 0, false
	}
	v = oneLineBreak(v)
	if first, before := l.added[v]; before {
		return first, true
	}
	lines := strings.Split(v, "\n")
	if len(lines) < 2 {
		return 0, false
	}
	if l.added == nil {
		l.added, l.middle, l.whats = map[string]int{}, map[string][]int{}, map[int]string{}
	}
	first = len(l.texts)
	last := first + len(lines) - 1
	l.added[v] = first
	l.firsts, l.lasts = append(l.firsts, first), append(l.lasts, valueEnd{first: first, last: last})
	for i, line := range lines[1 : len(lines)-1] {
		l.middle[line] = append(l.middle[line], first+1+i)
	}
	l.texts = append(append(l.texts, lines...), "")
	return first, true
}

func (l *lineValues) read(line string, n int, before, now map[int]lineRun, parts map[string]bool) (whole []wholeValue) {
	matched := func(id int, first bool) lineRun {
		run, goesOn := before[id-1]
		if !goesOn {
			run = lineRun{start: n, fromFirst: first}
		}
		run.bytes += len(l.texts[id])
		now[id] = run
		if goesOn && run.bytes >= partShown {
			parts[strings.TrimSpace(l.texts[id-1])], parts[strings.TrimSpace(l.texts[id])] = true, true
		}
		return run
	}
	for _, id := range l.middle[line] {
		matched(id, false)
	}
	for _, id := range l.firsts {
		if strings.HasSuffix(line, l.texts[id]) {
			matched(id, true)
		}
	}
	for _, end := range l.lasts {
		if strings.HasPrefix(line, l.texts[end.last]) {
			if run := matched(end.last, false); run.fromFirst && l.whats[end.first] != "" {
				whole = append(whole, wholeValue{start: run.start, what: l.whats[end.first]})
			}
		}
	}
	return whole
}

type lineReader struct {
	layers      []*scrubber
	before, now []map[int]lineRun
	parts       map[string]bool
	n           int
}

func (s *scrubber) lineReader() *lineReader {
	m := &lineReader{layers: s.layers(), parts: map[string]bool{}}
	for range m.layers {
		m.before, m.now = append(m.before, map[int]lineRun{}), append(m.now, map[int]lineRun{})
	}
	return m
}

func (m *lineReader) read(line string) (whole []wholeValue) {
	for i, layer := range m.layers {
		m.before[i], m.now[i] = m.now[i], m.before[i]
		clear(m.now[i])
		layer.mu.Lock()
		whole = append(whole, layer.lines.read(line, m.n, m.before[i], m.now[i], m.parts)...)
		layer.mu.Unlock()
	}
	m.n++
	return whole
}

func (m *lineReader) restart() {
	for i := range m.now {
		clear(m.now[i])
	}
}

func (m *lineReader) oldest() int {
	oldest := m.n
	for _, runs := range m.now {
		for _, run := range runs {
			if run.fromFirst {
				oldest = min(oldest, run.start)
			}
		}
	}
	return oldest
}

func (m *lineReader) shownParts() []string {
	delete(m.parts, "")
	return slices.Sorted(maps.Keys(m.parts))
}

func (s *scrubber) hideInLogs(parts []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parts == nil {
		s.parts = map[string]bool{}
	}
	for _, part := range parts {
		s.parts[part] = true
	}
}

func (s *scrubber) cleanLogText(t string) string {
	s.mu.Lock()
	parts := slices.Sorted(maps.Keys(s.parts))
	s.mu.Unlock()
	out := s.clean(hideFound(t, parts))
	if len(s.inLog(out)) > 0 {
		return redact.Mark
	}
	return out
}

func (s *scrubber) hideSpread(texts []any) []any {
	if !s.hasLines() {
		return texts
	}
	reader := s.lineReader()
	for _, t := range texts {
		if text, isText := t.(string); isText {
			reader.read(text)
			continue
		}
		reader.restart()
	}
	parts := reader.shownParts()
	if len(parts) == 0 {
		return texts
	}
	hidden := slices.Clone(texts)
	for i, t := range hidden {
		if text, isText := t.(string); isText {
			hidden[i] = hideFound(text, parts)
		}
	}
	return hidden
}

func (s *scrubber) hasLines() bool {
	return slices.ContainsFunc(s.layers(), func(layer *scrubber) bool {
		layer.mu.Lock()
		defer layer.mu.Unlock()
		return len(layer.lines.texts) > 0
	})
}
