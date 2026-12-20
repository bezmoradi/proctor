package runner

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"proctor/internal/expr"
)

const seqName = "seq"

type readScope struct {
	fact  any
	act   fakeAct
	acted bool
}

func (s readScope) wider(fake string) string {
	var why []string
	if mapField(s.fact, overflowMarkName) == true {
		advice := "; narrow the read with after, a mark saved before the scenario's first request, or with where"
		mark := overflowMarkName + ": true"
		if text, ok := mapField(s.fact, overflowWhyName).(string); ok && text != "" {
			mark, advice = mark+": "+text, ""
		}
		why = append(why, fmt.Sprintf("this read overflowed (%s), so it may hold more than this scenario's traffic, and the value found below may come from another scenario%s", mark, advice))
	}
	if s.acted {
		if oldest, ok := s.oldestSeq(); ok && oldest <= s.act.seq {
			why = append(why, fmt.Sprintf("this read reaches back before this scenario's first act on %s (step %s, when the fake's newest seq was %d): its entries up to seq %d came before that act, maybe from another scenario; narrow the read with after: a mark saved before that act", fake, s.act.step, s.act.seq, s.act.seq))
		}
	}
	return strings.Join(why, "; ")
}

func (s readScope) sent(fake, at string) string {
	seq, ok := s.entrySeq(at)
	switch {
	case !ok:
		return ""
	case !s.acted:
		return fmt.Sprintf("Proctor can't tell whether the entry with seq %d was sent during this scenario, since the scenario made no act on %s before this read", seq, fake)
	case seq > s.act.seq:
		return fmt.Sprintf("the entry with seq %d was sent during this scenario, after its first act on %s (step %s, at seq %d)", seq, fake, s.act.step, s.act.seq)
	}
	return fmt.Sprintf("the entry with seq %d was sent before this scenario's first act on %s (step %s, at seq %d), so maybe during another scenario", seq, fake, s.act.step, s.act.seq)
}

func (s readScope) oldestSeq() (uint64, bool) {
	entries, _ := mapField(s.fact, entriesName).([]any)
	var oldest uint64
	found := false
	for _, e := range entries {
		seq, ok := wholeNumber(mapField(e, seqName))
		if ok && (!found || seq < oldest) {
			oldest, found = seq, true
		}
	}
	return oldest, found
}

func (s readScope) entrySeq(at string) (uint64, bool) {
	loc := recordIndex.FindStringIndex(at)
	if loc == nil || at[:loc[0]] != "$."+entriesName {
		return 0, false
	}
	path, err := expr.ParsePath(at[:loc[1]])
	if err != nil {
		return 0, false
	}
	entry, _ := path.Select(s.fact)
	return wholeNumber(mapField(entry, seqName))
}

func mapField(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

func wholeNumber(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	return u, err == nil
}
