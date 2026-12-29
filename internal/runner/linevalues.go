package runner

import (
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/redact"
)

type joinedLines struct {
	text  string
	lines []string
	from  []int
}

func joinLines(lines []string) joinedLines {
	j := joinedLines{text: strings.Join(lines, lineBreak), lines: lines, from: make([]int, len(lines))}
	at := 0
	for i, line := range lines {
		j.from[i] = at
		at += len(line) + len(lineBreak)
	}
	return j
}

func (j joinedLines) lineAt(at int) int {
	i, found := slices.BinarySearch(j.from, at)
	if !found {
		i--
	}
	return i
}

func (j joinedLines) eachPart(span [2]int, visit func(line, from, to int)) {
	for i := j.lineAt(span[0]); i < len(j.lines) && j.from[i] < span[1]; i++ {
		from, to := max(span[0]-j.from[i], 0), min(span[1]-j.from[i], len(j.lines[i]))
		if from < to {
			visit(i, from, to)
		}
	}
}

func (s *scrubber) cleanLines(lines []string) []string {
	j := joinLines(lines)
	spans := make([][][2]int, len(lines))
	for _, span := range s.hiddenIn(j.text, nil, nil) {
		j.eachPart(span, func(line, from, to int) { spans[line] = append(spans[line], [2]int{from, to}) })
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = s.hide(line, spans[i])
	}
	return out
}

func (s *scrubber) walkList(list []any) []any {
	out := make([]any, len(list))
	var lines []string
	for i, e := range list {
		if line, isText := e.(string); isText {
			lines = append(lines, line)
		} else {
			out[i] = s.walk(e)
		}
		if _, goesOn := next(list, i).(string); !goesOn {
			for k, line := range s.cleanLines(lines) {
				out[i-len(lines)+1+k] = line
			}
			lines = nil
		}
	}
	return out
}

func next(list []any, i int) any {
	if i+1 == len(list) {
		return nil
	}
	return list[i+1]
}

func (s *scrubber) knownOver(lines []string) map[int][]string {
	if len(lines) < 2 || !s.holdsLines() {
		return nil
	}
	j := joinLines(lines)
	found := map[int][]string{}
	s.eachKnown(j.text, func(at int, value string, known knownForm) {
		if known.inLog && strings.Contains(value, lineBreak) {
			j.eachPart([2]int{at, at + len(value)}, func(line, _, _ int) { found[line] = addFound(found[line], []string{known.what}) })
		}
	})
	parts := map[string]bool{}
	for _, span := range s.spans(j.text, 0, len(j.text)) {
		if j.lineAt(span[0]) != j.lineAt(span[1]-1) {
			j.eachPart(span, func(line, from, to int) {
				if part := strings.TrimSpace(lines[line][from:to]); part != "" {
					parts[part] = true
				}
			})
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parts == nil {
		s.parts = map[string]bool{}
	}
	maps.Copy(s.parts, parts)
	return found
}

func (s *scrubber) holdsLines() bool {
	return slices.ContainsFunc(s.layers(), func(layer *scrubber) bool {
		layer.mu.Lock()
		defer layer.mu.Unlock()
		return len(layer.pairs.all) > 0
	})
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
