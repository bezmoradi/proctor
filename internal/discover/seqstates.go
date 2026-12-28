package discover

import (
	"fmt"
	"slices"
	"strings"

	"proctor/internal/model"
)

const (
	Searched    = "searched"
	NotSearched = "not_searched"

	maxNamedUnsearched = 10
)

type traced struct {
	op    string
	key   string
	state string
	to    string
}

func (en *seqEntry) move(op, key string, state map[string]any) (from, to string) {
	from, ok := state[key].(string)
	if !ok {
		from = en.cfg.Model.Start
	}
	if to = en.cfg.Model.Moves[op][from]; to != model.MoveRefused {
		state[key] = to
	}
	return from, to
}

func (en *seqEntry) trace(ops []string) ([]traced, error) {
	out := make([]traced, len(ops))
	if !en.cfg.Model.HasStates() {
		return out, nil
	}
	steps, err := en.steps(ops)
	if err != nil {
		return nil, err
	}
	state := map[string]any{}
	for i, s := range steps {
		if en.role(s.op) != roleMove && en.role(s.op) != roleRead {
			continue
		}
		var key any
		if v, ok := s.args[model.ModelKey]; ok {
			if key, err = en.cols[model.ModelKey].written(v); err != nil {
				return nil, err
			}
		}
		t := traced{op: s.op, key: keyOf(key)}
		if en.role(s.op) == roleMove {
			t.state, t.to = en.move(s.op, t.key, state)
		} else if now, ok := state[t.key].(string); ok {
			t.state = now
		} else {
			t.state = en.cfg.Model.Start
		}
		out[i] = t
	}
	return out, nil
}

func unsearchedModel(cfg model.Sequence) *ModelSearch {
	if !cfg.Model.HasStates() {
		return nil
	}
	ms := &ModelSearch{States: []StateSearch{}, Moves: []MoveSearch{}}
	for _, name := range cfg.Model.States {
		ms.States = append(ms.States, StateSearch{State: name, Status: NotSearched})
	}
	for _, op := range cfg.Operations {
		for _, name := range cfg.Model.States {
			if to, ok := cfg.Model.Moves[op][name]; ok {
				ms.Moves = append(ms.Moves, MoveSearch{Operation: op, State: name, To: to, Status: NotSearched})
			}
		}
	}
	return ms
}

func (en *seqEntry) search(steps []traced, catches []SequenceCatch) {
	if en.rep.Model == nil {
		return
	}
	last, caught := len(steps), false
	for _, c := range catches {
		if c.Step < last || c.Kind == CatchStep && c.Step == last {
			last, caught = c.Step, c.Kind == CatchStep
		}
	}
	unread := map[string][]traced{}
	for i, t := range steps[:last] {
		switch en.role(t.op) {
		case roleMove:
			if t.to != model.MoveRefused {
				unread[t.key] = nil
			}
			unread[t.key] = append(unread[t.key], t)
			if caught && i == last-1 {
				en.rep.Model.searchedMove(t)
			}
		case roleRead:
			en.rep.Model.searchedState(t.state)
			for _, m := range unread[t.key] {
				en.rep.Model.searchedMove(m)
			}
			unread[t.key] = nil
		}
	}
}

func (ms *ModelSearch) searchedState(name string) {
	for i := range ms.States {
		if ms.States[i].State == name {
			ms.States[i].Status = Searched
		}
	}
}

func (ms *ModelSearch) searchedMove(t traced) {
	i := slices.IndexFunc(ms.Moves, func(m MoveSearch) bool { return m.Operation == t.op && m.State == t.state })
	if i >= 0 {
		ms.Moves[i].Status = Searched
	}
}

func (ms *ModelSearch) unsearched() []string {
	var out []string
	for _, s := range ms.States {
		if s.Status == NotSearched {
			out = append(out, "state "+s.State)
		}
	}
	for _, m := range ms.Moves {
		if m.Status == NotSearched {
			out = append(out, m.Operation+" in state "+m.State)
		}
	}
	return out
}

func (ms *ModelSearch) counts() (states, moves int) {
	for _, s := range ms.States {
		if s.Status == Searched {
			states++
		}
	}
	for _, m := range ms.Moves {
		if m.Status == Searched {
			moves++
		}
	}
	return states, moves
}

func (ms *ModelSearch) Text() string {
	states, moves := ms.counts()
	return fmt.Sprintf("searched %d of %d states and %d of %d moves", states, len(ms.States), moves, len(ms.Moves))
}

func unsearchedText(names []string) string {
	more := ""
	if n := len(names) - maxNamedUnsearched; n > 0 {
		names, more = names[:maxNamedUnsearched], fmt.Sprintf(" and %d more, which --json lists", n)
	}
	return "not searched: " + strings.Join(names, ", ") + more + "; a move counts once a read follows it before the state changes again; give the sequences more steps or more cases"
}
