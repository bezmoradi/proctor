package discover

import (
	"fmt"
	"strings"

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
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("implication %s: unexercised: its if matched none of the %d fact(s) of %s that ran", im.ID, im.Facts, im.On))
		}
		for _, pr := range im.Problems {
			k.inconclusive = append(k.inconclusive, "implication "+im.ID+": "+pr)
		}
	}
	k.summary = fmt.Sprintf("implications found %d counterexample(s) in %d fact(s), %d of %d implication(s) exercised", k.found, facts, exercised, len(c.Implications))
	return k
}

func (o *Outcome) sequencesResult(c *model.Discovery, seeds []string) keyResult {
	if len(c.Sequences) == 0 {
		return keyResult{}
	}
	k := keyResult{found: len(o.SequenceCounterexamples)}
	ran := 0
	for _, sq := range o.Sequences {
		ran += sq.Executed
		if sq.Status == SequenceNotRun {
			k.inconclusive = append(k.inconclusive, "sequence "+sq.ID+": not run: "+sq.Reason)
			continue
		}
		for _, sc := range sq.Seeds {
			if sc.Executed == 0 {
				k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s, seed %d: no generated sequence ran to a pass or a catch", sq.ID, sc.Seed))
			}
		}
		if sq.NotRun > 0 {
			k.inconclusive = append(k.inconclusive, fmt.Sprintf("sequence %s: %d of the %d requested sequences weren't run: %s", sq.ID, sq.NotRun, sq.Requested, sq.Reason))
		}
	}
	k.summary = fmt.Sprintf("sequences found %d counterexample(s) in %d generated sequence(s) that ran, from seeds %s", k.found, ran, strings.Join(seeds, ", "))
	return k
}
