package commands

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"proctor/internal/discover"
)

func writeDiscoverState(w io.Writer, out *discover.Outcome) {
	for _, cp := range out.Checkpoints {
		steps := make([]string, len(cp.Checked))
		for i, k := range cp.Checked {
			steps[i] = strconv.Itoa(k)
		}
		checked := "none"
		if len(steps) > 0 {
			checked = strings.Join(steps, ", ")
		}
		fmt.Fprintf(w, "\n  checkpoint %s (%s): %s; invariants checked after step(s) %s of %d\n", safe(cp.Scenario), safe(cp.Specification), cp.Status, checked, cp.Steps)
		for _, d := range cp.Discards {
			fmt.Fprintf(w, "    step %d discarded: %s\n", d.Step, safe(cutLine(d.Reason)))
		}
		if cp.Reason != "" {
			fmt.Fprintf(w, "    %s\n", safe(cutLine(cp.Reason)))
		}
	}
	for _, im := range out.Implications {
		fmt.Fprintf(w, "\n  implication %s on %s: %s; %d fact(s), if matched %d, then held %d, failed %d\n", safe(im.ID), safe(im.On), im.Status, im.Facts, im.Applied, im.Held, im.Failed)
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
		for i, d := range sq.Discards {
			if i == maxShownDiscards {
				fmt.Fprintf(w, "    ... %d more discards in the JSON report\n", len(sq.Discards)-maxShownDiscards)
				break
			}
			fmt.Fprintf(w, "    discarded %s: %s\n", safe(d.Case), safe(cutLine(d.Reason)))
		}
	}
	for _, r := range out.SequenceReplayed {
		fmt.Fprintf(w, "\n  replay sequence %s %s (%s steps): %s", safe(r.Sequence), safe(r.Case), r.Steps, r.Status)
		if r.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(r.Reason)))
		}
	}
	if len(out.SequenceReplayed) > 0 {
		fmt.Fprintln(w)
	}
}

func foundLine(a discover.Assertion) string {
	return cutLine(strings.TrimSpace(a.Kind+" "+a.Target) + ": " + a.Message)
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
		fmt.Fprintf(w, "  original: %s\n  shrunk:   %s  (%s after %d runs", safe(cutLine(strings.Join(ce.Original, ", "))), safe(cutLine(strings.Join(ce.Shrunk, ", "))), ce.Shrink.Result, ce.Shrink.Attempts)
		if ce.Shrink.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(ce.Shrink.Reason))
		}
		fmt.Fprintln(w, ")")
		if len(ce.Also) > 0 {
			fmt.Fprintf(w, "  the same failure also came in: %s\n", safe(strings.Join(ce.Also, ", ")))
		}
	}
	for _, p := range out.SequencePromoted {
		fmt.Fprintf(w, "\nPROMOTED  sequence %s case %s: %s; run again without the generator: %s", safe(p.Sequence), safe(p.Case), safe(p.File), p.Rerun)
		if p.Reason != "" {
			fmt.Fprintf(w, " (%s)", safe(cutLine(p.Reason)))
		}
		fmt.Fprintln(w)
		for _, f := range p.Findings {
			fmt.Fprintf(w, "  proctor validate: %s\n", safe(cutLine(f)))
		}
	}
}
