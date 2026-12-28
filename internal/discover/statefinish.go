package discover

import (
	"fmt"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

func (o *Outcome) implicationsResult(c *model.Discovery) keyResult {
	if len(c.Implications) == 0 {
		return keyResult{}
	}
	k := keyResult{found: len(o.ImplicationCounterexamples)}
	facts, exercised := 0, 0
	for _, im := range o.Implications {
		facts += im.Facts
		if im.Status == ImplicationExercised {
			exercised++
		} else {
			k.inconclusive = append(k.inconclusive, "implication "+im.ID+": unexercised: "+unmatched(im.Facts, im.On))
		}
		for _, pr := range im.Problems {
			k.inconclusive = append(k.inconclusive, "implication "+im.ID+": "+pr)
		}
	}
	k.summary = fmt.Sprintf("implications found %s in %s, %d of %s exercised", plural.Count(k.found, "counterexample"), plural.Count(facts, "fact"), exercised, plural.Count(len(c.Implications), "implication"))
	return k
}

func (o *Outcome) sequencesResult(c *model.Discovery, seeds []string) keyResult {
	if len(c.Sequences) == 0 {
		return keyResult{}
	}
	k := keyResult{found: len(o.SequenceCounterexamples)}
	ran, sought, seen := 0, 0, 0
	var from []searched
	var all ModelSearch
	for _, sq := range o.Sequences {
		ran += sq.Executed
		if sq.Status == SequenceNotRun {
			k.inconclusive = append(k.inconclusive, "sequence "+sq.ID+": not run: "+sq.Reason)
			continue
		}
		for _, ms := range sq.MustSee {
			what := fmt.Sprintf("sequence %s: must_see %s %s: ", sq.ID, ms.On, ms.If)
			sought++
			if ms.Status == ImplicationExercised {
				seen++
			} else {
				k.inconclusive = append(k.inconclusive, what+"unexercised: "+unmatched(ms.Facts, ms.On)+"; "+reachMore)
			}
			for _, pr := range ms.Problems {
				k.inconclusive = append(k.inconclusive, what+pr)
			}
		}
		if sq.Model != nil {
			all.States, all.Moves = append(all.States, sq.Model.States...), append(all.Moves, sq.Model.Moves...)
			if left := sq.Model.unsearched(); len(left) > 0 {
				k.inconclusive = append(k.inconclusive, "sequence "+sq.ID+": "+unsearchedText(left))
			}
		}
		if sq.Unjudged > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s: %d of the %s %s; %s", sq.ID, sq.Unjudged, plural.Count(sq.Generated-sq.Duplicate, "distinct generated sequence"), firstUnjudged(sq.UnjudgedCases), runUnjudgedSteps))
		}
		from = append(from, searched{name: sq.ID, Search: sq.Search})
		if sq.Possible > 0 && sq.Executed == 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s: no possible sequence ran to a pass or a catch", sq.ID))
		}
		for _, sc := range sq.Seeds {
			if sc.Executed == 0 {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s, seed %d: no generated sequence ran to a pass or a catch", sq.ID, sc.Seed))
			}
		}
		if sq.NotRun > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s: %d of the %s weren't run: %s", sq.ID, sq.NotRun, plural.Count(sq.Requested, "requested sequence"), sq.Reason))
		}
	}
	k.summary = fmt.Sprintf("sequences found %s in %s that ran, %s", plural.Count(k.found, "counterexample"), plural.Count(ran, "generated sequence"), searchedFrom(from, sequencesUnit, seeds))
	if sought > 0 {
		k.summary += fmt.Sprintf(", %d of %d must_see exercised", seen, sought)
	}
	if len(all.States) > 0 {
		k.summary += ", " + all.Text()
	}
	return k
}

func fromSeeds(seeds []string) string {
	if len(seeds) == 1 {
		return "from seed " + seeds[0]
	}
	return "from seeds " + strings.Join(seeds, ", ")
}

const reachMore = "give the sequences what reaches it, such as more steps, more cases or other values, or correct the if"

func unmatched(facts int, on string) string {
	switch facts {
	case 0:
		return "no fact of " + on + " ran, so its if matched none"
	case 1:
		return "its if didn't match the 1 fact of " + on + " that ran"
	}
	return fmt.Sprintf("its if matched none of the %d facts of %s that ran", facts, on)
}
