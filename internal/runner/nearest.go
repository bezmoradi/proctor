package runner

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"proctor/internal/expr"
)

const (
	leastShared = 3
	lineContext = 100
	outputKept  = 120
)

var saysHowItEnded = map[string]bool{"$.exit_code": true, "$.exited": true, "$.signal": true}

func (r *Runner) explainContains(target, want, text string, red []string) explainer {
	if r.hiddenTarget(target, red) || len(text) < longText && !strings.Contains(text, "\n") {
		return nil
	}
	return func(s *scrubber) []string {
		if s.clean(want) != want {
			return []string{"the expected text holds a hidden value, so the nearest text isn't shown: it would tell how much of the hidden value is there"}
		}
		part, at := longestShared(want, text)
		if utf8.RuneCountInString(part) < leastShared {
			return []string{fmt.Sprintf("no %d characters in a row of the expected text are in it, and it ends with %s", leastShared, s.ending(text))}
		}
		from, startsInside := s.outside(text, at)
		to, endsInside := s.outside(text, at+len(part))
		if startsInside || endsInside {
			return []string{"the nearest text reaches into a hidden value, so it isn't shown"}
		}
		what, start := CompactJSON(s.clean(part)), from
		if len(part) > 2*stopContext {
			start = to - stopContext
			what = "the one from " + s.window(part, 0, stopContext/2) + " to " + s.window(part, len(part), -stopContext)
		}
		return []string{fmt.Sprintf("the longest part of it there is %s, at %s, in %s", what, position(text, from), s.lines(text, start, to))}
	}
}

func (r *Runner) explainFound(target string, hit expr.ExcludedHit, red []string) explainer {
	if r.hiddenTarget(target, red) {
		return nil
	}
	return func(s *scrubber) []string {
		from, startsInside := s.outside(hit.Text, hit.At)
		to, endsInside := s.outside(hit.Text, hit.At+hit.Len)
		if startsInside || endsInside {
			return []string{"what the pattern matches reaches into a hidden value, so it isn't shown"}
		}
		found := s.window(hit.Text[:to], from, min(to-from, lineContext))
		return []string{fmt.Sprintf("the pattern matches %s, at %s, in %s", found, position(hit.Text, from), s.lines(hit.Text, from, to))}
	}
}

func longestShared(want, text string) (part string, at int) {
	length := sort.Search(min(len(want), len(text)), func(n int) bool {
		_, found := sharedOf(want, text, n+1)
		return !found
	})
	at, _ = sharedOf(want, text, length)
	part = text[at : at+length]
	for part != "" && !utf8.RuneStart(part[0]) {
		part, at = part[1:], at+1
	}
	for part != "" {
		if last, size := utf8.DecodeLastRuneInString(part); last != utf8.RuneError || size != 1 {
			break
		}
		part = part[:len(part)-1]
	}
	return part, at
}

const hashBase = 1_099_511_628_211

func sharedOf(want, text string, n int) (at int, found bool) {
	if n == 0 {
		return 0, true
	}
	starts := map[uint64][]int{}
	eachHash(want, n, func(at int, hash uint64) bool {
		starts[hash] = append(starts[hash], at)
		return false
	})
	eachHash(text, n, func(k int, hash uint64) bool {
		found = slices.ContainsFunc(starts[hash], func(w int) bool { return want[w:w+n] == text[k:k+n] })
		at = k
		return found
	})
	return at, found
}

func eachHash(text string, n int, stop func(at int, hash uint64) bool) {
	hash, oldest := uint64(0), uint64(1)
	for range n - 1 {
		oldest *= hashBase
	}
	for i := range len(text) {
		if i >= n {
			hash -= uint64(text[i-n]) * oldest
		}
		hash = hash*hashBase + uint64(text[i])
		if i >= n-1 && stop(i-n+1, hash) {
			return
		}
	}
}

func (s *scrubber) lines(text string, from, to int) string {
	first := strings.LastIndexByte(text[:from], '\n') + 1
	first = strings.LastIndexByte(text[:max(first-1, 0)], '\n') + 1
	last := to
	for range 2 {
		if next := strings.IndexByte(text[last:], '\n'); next >= 0 {
			last += next + 1
		} else {
			last = len(text)
		}
	}
	first, last = max(first, from-lineContext), min(last, to+lineContext)
	shown := s.window(text, first, last-first)
	if first > 0 {
		shown = "…" + shown
	}
	return shown
}

func (s *scrubber) ending(text string) string {
	text = strings.TrimRight(text, " \r\n")
	from := max(len(text)-outputKept, 0)
	if next := strings.IndexByte(text[from:], '\n'); from > 0 && next >= 0 {
		from += next + 1
	}
	return s.window(text, len(text), from-len(text))
}

func (r *Runner) aboutProgram(a Assertion, fact any, red []string) Assertion {
	program, _ := fact.(map[string]any)
	if _, isCommand := program["command"].(string); !isCommand {
		if _, isJob := program["job"].(string); !isJob {
			return a
		}
	}
	a.Message += stoppedAtLimit(program)
	if !saysHowItEnded[a.Target] {
		return a
	}
	where := a.explain
	a.explain = func(s *scrubber) []string {
		var ends []string
		for _, name := range []string{"stderr_text", "stdout_text", "text"} {
			if text, _ := program[name].(string); strings.TrimSpace(text) != "" && !r.hiddenTarget("$."+name, red) {
				ends = append(ends, "$."+name+howItEnds(program, name)+s.ending(text))
			}
		}
		var lines []string
		if len(ends) > 0 {
			lines = append(lines, strings.Join(ends, "; "))
		}
		if where != nil {
			lines = append(lines, where(s)...)
		}
		return lines
	}
	return a
}

func howItEnds(program map[string]any, name string) string {
	if program[strings.TrimSuffix(name, "text")+"truncated"] == true {
		return " was cut, so its real end isn't known; what was kept ends with "
	}
	return " ends with "
}

func stoppedAtLimit(program map[string]any) string {
	if program["timed_out"] != true {
		return ""
	}
	after := ""
	if ms, err := strconv.ParseFloat(CompactJSON(program["duration_ms"]), 64); err == nil {
		after = fmt.Sprintf(" after %.1f s", ms/1000)
	}
	return "; Proctor stopped the program" + after + ", for its time limit"
}
