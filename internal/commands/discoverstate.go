package commands

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/discover"
)

func writeDiscoverState(w io.Writer, out *discover.Outcome) {
	for _, cp := range out.Checkpoints {
		steps := make([]string, len(cp.Checked))
		for i, k := range cp.Checked {
			steps[i] = strconv.Itoa(k)
		}
		checked := fmt.Sprintf("none of its %s", plural.Count(cp.Steps, "step"))
		switch len(steps) {
		case 0:
		case 1:
			checked = fmt.Sprintf("step %s of %d", steps[0], cp.Steps)
		default:
			checked = fmt.Sprintf("steps %s of %d", strings.Join(steps, ", "), cp.Steps)
		}
		fmt.Fprintf(w, "\n  checkpoint %s (%s): %s; invariants checked after %s\n", safe(cp.Scenario), safe(cp.Specification), cp.Status, checked)
		for _, d := range cp.Discards {
			fmt.Fprintf(w, "    step %d discarded: %s\n", d.Step, safe(cutLine(d.Reason)))
		}
		if cp.Reason != "" {
			fmt.Fprintf(w, "    %s\n", safe(cutLine(cp.Reason)))
		}
	}
	for _, im := range out.Implications {
		fmt.Fprintf(w, "\n  implication %s on %s: %s; %s, if matched %d, then held %d, failed %d\n", safe(im.ID), safe(im.On), im.Status, plural.Count(im.Facts, "fact"), im.Applied, im.Held, im.Failed)
		for _, p := range im.Problems {
			fmt.Fprintf(w, "    %s\n", safe(cutLine(p)))
		}
	}
	for _, sq := range out.Sequences {
		fmt.Fprintf(w, "\n  sequence %s (from %s, %s): %s\n", safe(sq.ID), safe(sq.From), safe(sq.Specification), sq.Status)
		for _, sc := range sq.Seeds {
			fmt.Fprintf(w, "    seed %d: %s\n", sc.Seed, countsLine(sc.Counts))
		}
		if sq.Reason != "" {
			fmt.Fprintf(w, "    %s\n", safe(cutLine(sq.Reason)))
		}
		writeDiscards(w, sq.Discards)
		writeUnjudged(w, sq.UnjudgedCases)
	}
}

func writeDiscoverStateFound(w io.Writer, out *discover.Outcome) {
	for _, cp := range out.Checkpoints {
		for _, c := range cp.Catches {
			fmt.Fprintf(w, "\nCHECKPOINT  %s after step %d (%s): invariant %s: %s\n", safe(cp.Scenario), c.Step, safe(c.StepID), safe(c.Invariant), safe(foundLine(c.Assertion)))
		}
	}
	for _, ce := range out.ImplicationCounterexamples {
		fmt.Fprintf(w, "\nIMPLICATION  %s on %s, scenario %s, step %s: %s\n", safe(ce.Implication), safe(ce.On), safe(ce.Scenario), safe(ce.Step), safe(foundLine(ce.Assertion)))
		if ce.Row != nil {
			fmt.Fprintf(w, "  row: %s\n", safe(cutLine(ce.Row.Row)))
		}
		if len(ce.Also) > 0 {
			fmt.Fprintf(w, "  the same assertion also failed in: %s\n", safe(strings.Join(ce.Also, ", ")))
		}
		writeFailedWith(w, "  ", discover.FailedWith{Others: ce.Others})
	}
	for _, ce := range out.SequenceCounterexamples {
		fmt.Fprintf(w, "\nSEQUENCE  %s case %s", safe(ce.Sequence), safe(ce.Case))
		if ce.Seed != 0 {
			fmt.Fprintf(w, " (seed %d)", ce.Seed)
		}
		c := ce.Catch
		if c.Kind == discover.CatchInvariant {
			fmt.Fprintf(w, ": after step %d (%s): invariant %s: %s\n", c.Step, safe(c.Operation), safe(c.Invariant), safe(foundLine(c.Assertion)))
		} else {
			fmt.Fprintf(w, ": step %d (%s): %s\n", c.Step, safe(c.Operation), safe(foundLine(c.Assertion)))
		}
		fmt.Fprintf(w, "  original: %s\n  shrunk:   %s  (%s after %s", safe(cutLine(strings.Join(ce.Original, ", "))), safe(cutLine(strings.Join(ce.Shrunk, ", "))), safe(ce.Shrink.Result), plural.Count(ce.Shrink.Attempts, "run"))
		if ce.Shrink.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(ce.Shrink.Reason))
		}
		fmt.Fprintln(w, ")")
		if len(ce.Also) > 0 {
			fmt.Fprintf(w, "  the same failure also came in: %s\n", safe(strings.Join(ce.Also, ", ")))
		}
		if ce.FoundShrinking != "" {
			fmt.Fprintf(w, "  found while shrinking %s\n", safe(ce.FoundShrinking))
		}
		for i, o := range ce.Others {
			if i == maxShownOthers {
				break
			}
			where := fmt.Sprintf("step %d (%s)", o.Step, o.Operation)
			if o.Kind == discover.CatchInvariant {
				where = "after " + where + ": invariant " + o.Invariant
			}
			writeOther(w, "  ", where, o.Assertion)
		}
		writeMoreOthers(w, "  ", len(ce.Others))
		writeSkippedCleanup(w, "  ", ce.SkippedCleanup)
	}
}

func writeExpectations(w io.Writer, eo *discover.ExpectationsOutcome) {
	if eo == nil {
		return
	}
	fmt.Fprintf(w, "\n  expectations: %d changed one at a time: %d killed, %d check nothing, %d not mutated, %d inconclusive\n", len(eo.Results), eo.Killed, eo.ChecksNothing, eo.NotMutated, eo.Inconclusive)
	for _, b := range eo.Baselines {
		fmt.Fprintf(w, "    %s unchanged (%s): %s", safe(b.Scenario), safe(b.Specification), b.Status)
		if a := b.Assertion; a != nil {
			fmt.Fprintf(w, ": step %s: %s", safe(a.Step), safe(foundLine(*a)))
		}
		if b.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(b.Reason)))
		}
		fmt.Fprintln(w)
		writeFailedWith(w, "      ", b.FailedWith)
	}
	for _, x := range eo.Results {
		if x.Status == discover.ExpectationChecksNothing {
			continue
		}
		fmt.Fprintf(w, "    %s step %s: %s%s: %s", safe(x.Scenario), safe(x.Step), safe(x.Label()), expectationChange(x), x.Status)
		if x.Status != discover.ExpectationKilled && x.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(x.Reason)))
		}
		fmt.Fprintln(w)
		writeFailedWith(w, "      ", discover.FailedWith{Others: x.Others})
	}
	for _, x := range eo.Results {
		if x.Status != discover.ExpectationChecksNothing {
			continue
		}
		fmt.Fprintf(w, "\nCHECKS NOTHING  %s step %s: %s%s: %s\n", safe(x.Scenario), safe(x.Step), safe(x.Label()), expectationChange(x), x.Reason)
	}
}

func expectationChange(x discover.Expectation) string {
	switch {
	case x.Mutated != "":
		return " " + safe(cutLine(x.Original)) + " changed to " + safe(cutLine(x.Mutated))
	case x.Original != "":
		return " " + safe(cutLine(x.Original))
	}
	return ""
}
