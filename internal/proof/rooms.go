package proof

import (
	"math/big"
	"slices"
)

type offer struct {
	least, most   *big.Int
	site, watched int
}

type realRooms struct {
	watched  []Watch
	unseen   bool
	refusing *offer
	number   *big.Int
}

func (r *realRooms) pick(o offer) *big.Int {
	if o.least.Cmp(o.most) >= 0 {
		return o.least
	}
	switch {
	case o.site == 0 || o.watched >= MostWatched:
		r.unseen = true
		return o.least
	case o.watched >= len(r.watched) || r.watched[o.watched].Site != o.site:
		return o.least
	}
	n := r.watched[o.watched].Value
	if n.Cmp(o.least) < 0 || n.Cmp(o.most) > 0 {
		if r.refusing == nil {
			r.refusing, r.number = &o, n
		}
		return o.least
	}
	return n
}

func (q *inquiry) asReal(s *study, real Outcome) (*study, error) {
	rooms := &realRooms{watched: real.Watched}
	all, err := q.picked(s, []picker{rooms.pick})
	switch {
	case err != nil:
		return nil, err
	case rooms.unseen || len(all) == 0:
		return nil, nil
	case rooms.refusing != nil:
		err := flawed("Go gives a longer list room for %s items, and the translated function allows %s to %s", rooms.number, rooms.refusing.least, rooms.refusing.most)
		return nil, q.forInput(s.input, err)
	}
	if err := q.sameAs(s, all[0].run, real); err != nil {
		return nil, err
	}
	return all[0], q.function.sameWatched(s.input, all[0].run.Outcome, real)
}

func (f Function) withoutRooms(o Outcome) Outcome {
	rooms := map[int]bool{}
	anyStep(f.Steps, func(s Step) bool {
		if s.Kind == StepWatchRoom {
			rooms[s.Place.Site] = true
		}
		return false
	})
	o.Watched = slices.DeleteFunc(slices.Clone(o.Watched), func(w Watch) bool { return rooms[w.Site] })
	return o
}

func (k StepKind) Watches() bool {
	return k == StepLarge || k == StepCalled || k == StepWraps || k == StepWatch || k == StepWatchRoom || k == StepWatchBranch
}
