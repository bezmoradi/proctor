package integrity

import (
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

func (f *discoveryFile) checkSequenceStates(mw string, sq model.Sequence, steps map[string]*model.Step, need func(role, op string, args ...string) bool) {
	m := sq.Model
	if m.Writes != nil || m.Deletes != nil {
		f.add(dscSequences, "%s has both writes or deletes and states; a model keeps either the value each write gives a key, or the state each move leads to, so give it one of the two", mw)
	}
	var lacks []string
	for _, part := range []struct {
		key   string
		empty bool
	}{{"states", len(m.States) == 0}, {"start", m.Start == ""}, {"moves", len(m.Moves) == 0}, {"reads", len(m.Reads) == 0}} {
		if part.empty {
			lacks = append(lacks, part.key)
		}
	}
	if len(lacks) > 0 {
		f.add(dscSequences, "%s has no %s; a model with states needs states, the start among them, the moves between them, and a read that shows the state", mw, strings.Join(lacks, ", "))
	}
	seen := map[string]bool{}
	for _, name := range m.States {
		switch {
		case name == "" || name == model.MoveRefused:
			f.add(dscSequences, "%s: states has %q, which can't name a state; %s says that a move must be refused", mw, name, model.MoveRefused)
		case seen[name]:
			f.add(dscSequences, "%s: states lists %s twice; list it once", mw, name)
		}
		seen[name] = true
	}
	if m.Start != "" && !seen[m.Start] {
		f.add(dscSequences, "%s: start %s isn't one of states (%s)", mw, m.Start, nameList(m.States))
	}
	refuses := false
	for _, op := range slices.Sorted(maps.Keys(m.Moves)) {
		refuses = slices.Contains(slices.Collect(maps.Values(m.Moves[op])), model.MoveRefused) || refuses
		if need("moves", op) {
			f.checkMove(mw+".moves."+op, m, op, m.Moves[op], steps[op])
		}
	}
	for _, op := range slices.Sorted(maps.Keys(m.Reads)) {
		rd := m.Reads[op]
		if !need("reads", op) {
			continue
		}
		rw := mw + ".reads." + op
		f.checkModelRead(rw, op, rd, steps[op])
		if rd.Absent.Kind != 0 {
			f.add(dscSequences, "%s: absent has no meaning with states, since what no move changed is in start; remove it", rw)
		}
	}
	f.checkStateKeys(mw, sq)
	f.checkRefused(mw, m, refuses)
	f.checkStateReach(mw, sq)
}

func (f *discoveryFile) checkMove(where string, m *model.SequenceModel, op string, move map[string]string, st *model.Step) {
	var silent []string
	for _, name := range m.States {
		if _, ok := move[name]; !ok {
			silent = append(silent, name)
		}
	}
	if len(silent) > 0 {
		f.add(dscSequences, "%s doesn't say what %s does in %s; give each state the one it changes to, or %s when it must be refused there", where, op, strings.Join(silent, ", "), model.MoveRefused)
	}
	for _, from := range slices.Sorted(maps.Keys(move)) {
		if !slices.Contains(m.States, from) {
			f.add(dscSequences, "%s: %s isn't one of states (%s)", where, from, nameList(m.States))
		}
		if to := move[from]; to != model.MoveRefused && !slices.Contains(m.States, to) {
			f.add(dscSequences, "%s: %s changes to %q, which is neither one of states (%s) nor %s", where, from, to, nameList(m.States), model.MoveRefused)
		}
	}
	if st == nil {
		return
	}
	for _, part := range []struct {
		key  string
		used bool
	}{
		{"save", st.Save != nil}, {"as", st.As != ""}, {"repeat", st.Repeat != nil}, {"retry", st.Retry != nil},
		{"eventually", st.Eventually != nil}, {"consistently", st.Consistently != nil}, {"never", st.Never != nil},
	} {
		if part.used {
			f.add(dscSequences, "%s: step %s uses %s; a move is one plain call that can be made in any state, and be refused, so remove it or name another step", where, op, part.key)
		}
	}
}

func (f *discoveryFile) checkStateKeys(mw string, sq model.Sequence) {
	var with, without []string
	for _, op := range slices.Sorted(maps.Keys(sq.Model.Moves)) {
		with, without = splitKeyed(sq, op, with, without)
	}
	for _, op := range slices.Sorted(maps.Keys(sq.Model.Reads)) {
		with, without = splitKeyed(sq, op, with, without)
	}
	if len(with) > 0 && len(without) > 0 {
		f.add(dscSequences, "%s: %s %s the argument %s, but %s %s; with it each key has a state of its own, so give it to every move and read, or to none", mw,
			strings.Join(with, ", "), plural.Word(len(with), "has", "have"), model.ModelKey, strings.Join(without, ", "), plural.Word(len(without), "doesn't", "don't"))
	}
}

func splitKeyed(sq model.Sequence, op string, with, without []string) (keyed, bare []string) {
	if _, ok := sq.Arguments[op][model.ModelKey]; ok {
		return append(with, op), without
	}
	return with, append(without, op)
}

func (f *discoveryFile) checkRefused(mw string, m *model.SequenceModel, refuses bool) {
	rw := mw + ".refused"
	switch {
	case refuses && m.Refused == nil:
		f.add(dscSequences, "%s is required: what a move that must be refused is answered with, written as a step's expect, such as refused: { equal: { $.body.error: wrong_state } }", rw)
		return
	case m.Refused == nil:
		return
	case !refuses:
		f.add(dscSequences, "%s is never used: no move is %s in any state; remove it, or say where a move must be refused", rw, model.MoveRefused)
	case m.Refused.Count() == 0:
		f.add(dscSequences, "%s states no claim, so a move that is accepted would pass; give what the answer must be, written as a step's expect", rw)
		return
	}
	mark := len(f.r.Findings)
	f.r.checkExpect(f.p, rw, "the refusal can never hold", true, m.Refused)
	for j := mark; j < len(f.r.Findings); j++ {
		f.r.Findings[j].Rule = dscSequences
	}
	out, negative := splitExpectValues(m.Refused)
	switch names, err := references(append(out, negative...)); {
	case err != nil:
		f.add(dscSequences, "%s: %v", rw, err)
	case len(names) > 0:
		f.add(dscSequences, "%s: ${%s} can't be used here: the same answer is expected of every refused move, whatever ran before it; write the value itself", rw, names[0])
	}
}

func (f *discoveryFile) checkStateReach(mw string, sq model.Sequence) {
	m := sq.Model
	if !slices.Contains(m.States, m.Start) || len(m.Moves) == 0 {
		return
	}
	steps := map[string]int{m.Start: 0}
	farthest := m.Start
	for queue := []string{m.Start}; len(queue) > 0; queue = queue[1:] {
		farthest = queue[0]
		for _, op := range slices.Sorted(maps.Keys(m.Moves)) {
			to, ok := m.Moves[op][farthest]
			if _, known := steps[to]; !ok || known || !slices.Contains(m.States, to) {
				continue
			}
			steps[to] = steps[farthest] + 1
			queue = append(queue, to)
		}
	}
	var never []string
	for _, name := range m.States {
		if _, ok := steps[name]; !ok {
			never = append(never, name)
		}
	}
	if len(never) > 0 {
		f.add(dscSequences, "%s: no moves lead from %s to %s; add the move that does, or remove %s", mw, m.Start, strings.Join(never, ", "), plural.Word(len(never), "the state", "the states"))
	}
	if least := steps[farthest] + 2; sq.Length != nil && sq.Length.Max < least {
		f.add(dscSequences, "%s: length.max is %d, but a sequence needs %d steps to try a move in state %s: %d to reach it, the move, and a read after it; raise length.max", mw, sq.Length.Max, least, farthest, least-2)
	}
}
