package proof

import (
	"fmt"
	"math/big"
	"slices"
)

const (
	MostTurns   = mostTurns
	MostWatched = 512
)

type Watch struct {
	Site  int
	Value *big.Int
}

func (w *walker) watched(s Step, st state) error {
	if s.Kind != StepWatchBranch {
		return nil
	}
	cond, err := typed(s.Condition, Bool, st.vars)
	if err != nil {
		return err
	}
	met := w.name("met", cond)
	if isZero(met) {
		return nil
	}
	taken := w.name("then", Both(*st.live, met))
	w.sides = append(w.sides, side{taken, visit{place: s.Place, yes: true, turn: w.turn}})
	_, err = w.steps(s.Then, st.on(taken))
	return err
}

func ofBranches(sides []side) []side {
	return slices.DeleteFunc(slices.Clone(sides), func(s side) bool { return s.place.Site != 0 || s.of != nil })
}

func (r *exactRun) watch(s Step, env environment) error {
	left := r.left
	r.left = mostRun
	defer func() { r.left = left }()
	if s.Kind == StepWatchBranch {
		if taken, err := r.met(s.Condition, s.Place, env); err != nil || !taken {
			return err
		}
		_, err := r.steps(s.Then, env)
		return err
	}
	if len(r.watched) == MostWatched {
		return nil
	}
	v, err := r.value(s.Values[0], env)
	if err != nil {
		return err
	}
	r.watched = append(r.watched, Watch{s.Place.Site, v.number})
	return nil
}

func (f Function) sameWatched(c Case, own, real Outcome) error {
	for i := range max(len(own.Watched), len(real.Watched)) {
		ended, stopped := i == len(own.Watched), i == len(real.Watched)
		switch {
		case ended && real.Panic != "":
			return nil
		case ended || stopped || own.Watched[i].Site != real.Watched[i].Site:
			return fmt.Errorf("Proctor's own steps and the compiled function disagree on what is calculated: for %s Proctor %s, and the function %s; %s",
				f.shown(c), f.nextWatched(own.Watched[i:]), f.nextWatched(real.Watched[i:]), ourMistake)
		case own.Watched[i].Value.Cmp(real.Watched[i].Value) != 0:
			s := f.watchStep(own.Watched[i].Site)
			of := Variable{Type: s.Values[0].Type}
			return fmt.Errorf("Proctor's own steps and the compiled function disagree on the value of %q at %s: for %s Proctor gets %s, and the function gives %s; %s",
				s.What, s.Place, f.shown(c), valueText(of, own.Watched[i].Value), valueText(of, real.Watched[i].Value), ourMistake)
		}
	}
	return nil
}

func (f Function) nextWatched(rest []Watch) string {
	if len(rest) == 0 {
		return "ends there"
	}
	s := f.watchStep(rest[0].Site)
	return fmt.Sprintf("goes on with %q at %s", s.What, s.Place)
}

func (f Function) watchStep(site int) Step {
	var found Step
	anyStep(f.Steps, func(s Step) bool {
		if s.Kind.Watches() && s.Place.Site == site {
			found = s
		}
		return found.Kind != ""
	})
	return found
}
