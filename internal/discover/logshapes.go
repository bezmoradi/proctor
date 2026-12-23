package discover

import (
	"fmt"
	"slices"
	"strings"
)

const (
	anyWords     = ""
	maxWordPairs = 1 << 20
)

type logShape struct {
	level string
	words []string
}

type logShapes struct {
	list []logShape
}

func logWords(target string) (string, []string) {
	level, text, _ := strings.Cut(target, " ")
	return level, strings.Fields(text)
}

func (s logShape) covers(level string, message []string) bool {
	if s.level != level {
		return false
	}
	at, from, back := 0, -1, 0
	for i := 0; i < len(message); {
		switch {
		case at < len(s.words) && s.words[at] == anyWords:
			at++
			from, back = at, i
		case at < len(s.words) && s.words[at] == message[i]:
			at++
			i++
		case from >= 0:
			back++
			at, i = from, back
		default:
			return false
		}
	}
	for at < len(s.words) && s.words[at] == anyWords {
		at++
	}
	return at == len(s.words)
}

func (s *logShapes) at(target string) int {
	if s == nil {
		return -1
	}
	level, message := logWords(target)
	return slices.IndexFunc(s.list, func(x logShape) bool { return x.covers(level, message) })
}

func (s *logShapes) identity(target string) string {
	if i := s.at(target); i >= 0 {
		return fmt.Sprintf("%s %q", s.list[i].level, s.list[i].words)
	}
	return target
}

func (s *logShapes) wordsOf(target string) []string {
	if i := s.at(target); i >= 0 {
		return s.list[i].words
	}
	_, message := logWords(target)
	return message
}

func (s *logShapes) common(a, b Assertion) ([]string, int) {
	levelA, _ := logWords(a.Target)
	levelB, _ := logWords(b.Target)
	if a.Kind != KindUnexpectedLog || b.Kind != KindUnexpectedLog || levelA != levelB {
		return nil, 0
	}
	return commonWords(s.wordsOf(a.Target), s.wordsOf(b.Target))
}

func (s *logShapes) learn(before, after []Assertion) {
	if s == nil {
		return
	}
	for _, a := range before {
		if a.Kind != KindUnexpectedLog || among(after, a) {
			continue
		}
		best, shared, with := []string(nil), 0, Assertion{}
		for _, b := range after {
			if words, n := s.common(a, b); n > shared && !among(before, b) {
				best, shared, with = words, n, b
			}
		}
		if shared == 0 {
			continue
		}
		level, _ := logWords(a.Target)
		for _, target := range []string{a.Target, with.Target} {
			if i := s.at(target); i >= 0 {
				s.list = slices.Delete(s.list, i, i+1)
			}
		}
		s.list = append(s.list, logShape{level: level, words: best})
	}
}

func among(list []Assertion, a Assertion) bool {
	return slices.ContainsFunc(list, func(b Assertion) bool { return a.key() == b.key() })
}

func commonWords(a, b []string) ([]string, int) {
	if len(a)*len(b) > maxWordPairs {
		return nil, 0
	}
	longest := make([][]int, len(a)+1)
	for i := range longest {
		longest[i] = make([]int, len(b)+1)
	}
	for i, word := range slices.Backward(a) {
		for j := len(b) - 1; j >= 0; j-- {
			longest[i][j] = max(longest[i+1][j], longest[i][j+1])
			if word == b[j] && word != anyWords {
				longest[i][j] = longest[i+1][j+1] + 1
			}
		}
	}
	shared := longest[0][0]
	if shared == 0 || 2*shared < max(steadyCount(a), steadyCount(b)) {
		return nil, 0
	}
	var out []string
	gap := func() {
		if len(out) == 0 || out[len(out)-1] != anyWords {
			out = append(out, anyWords)
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j] && a[i] != anyWords:
			out = append(out, a[i])
			i, j = i+1, j+1
		case longest[i+1][j] >= longest[i][j+1]:
			gap()
			i++
		default:
			gap()
			j++
		}
	}
	if i < len(a) || j < len(b) {
		gap()
	}
	return out, shared
}

func steadyCount(words []string) int {
	n := 0
	for _, w := range words {
		if w != anyWords {
			n++
		}
	}
	return n
}

func assertionsOf(fails []Failure) []Assertion {
	out := make([]Assertion, len(fails))
	for i, f := range fails {
		out[i] = f.Assertion
	}
	return out
}

func catchAssertions(catches []SequenceCatch) []Assertion {
	out := make([]Assertion, len(catches))
	for i, c := range catches {
		out[i] = c.Assertion
	}
	return out
}

func (a Assertion) sameLevel(b Assertion) bool {
	levelA, _ := logWords(a.Target)
	levelB, _ := logWords(b.Target)
	return a.Kind == KindUnexpectedLog && b.Kind == KindUnexpectedLog && levelA == levelB
}

func otherMessage(saved Assertion, again []Assertion) string {
	i := slices.IndexFunc(again, saved.sameLevel)
	if i < 0 {
		return ""
	}
	return "the application logged another message at the same level, so whether it is the same failure can't be told: " + again[i].Message
}
