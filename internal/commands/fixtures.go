package commands

import (
	"fmt"
	"io"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/runner"
)

func writeFixturesLine(w io.Writer, out *runner.Outcome) {
	for _, fr := range out.Fixtures {
		line := fmt.Sprintf("%s (%s, %.1fs", fr.Result, plural.Count(len(fr.Steps), "step"), fr.DurationMS/1000)
		passed, failed := 0, ""
		for _, rf := range fr.Refreshes {
			if rf.Result == runner.Pass {
				passed++
			} else {
				failed = rf.Before
			}
		}
		switch {
		case passed == 1:
			line += ", refreshed once"
		case passed > 1:
			line += fmt.Sprintf(", refreshed %d times", passed)
		}
		line += ")"
		if fr.Reason != "" {
			line += " " + safe(fr.Reason)
		}
		if failed != "" {
			line += ", then the refresh before " + safe(failed) + " failed (" + runner.ReasonFixtureRefreshFailed + ")"
		}
		if fr.Instance > 0 && len(out.Fixtures) > 1 {
			line += fmt.Sprintf("  [instance %d]", fr.Instance)
		}
		fmt.Fprintf(w, "Fixtures:        %s\n", line)
	}
}

func writeFixtures(w io.Writer, out *runner.Outcome) {
	for _, fr := range out.Fixtures {
		tag := ""
		if fr.Instance > 0 && len(out.Fixtures) > 1 {
			tag = fmt.Sprintf("  [instance %d]", fr.Instance)
		}
		if fr.Result == runner.Error {
			fmt.Fprintf(w, "%-8s fixtures%s  (%s)\n", fr.Result, tag, safe(fr.Reason))
			if fr.Message != "" {
				fmt.Fprintf(w, "           %s\n", safe(fr.Message))
			}
			for _, st := range fr.Steps {
				if st.Result != runner.Pass {
					writeStepLine(w, st)
				}
			}
		}
		for _, rf := range fr.Refreshes {
			if rf.Result == runner.Pass {
				continue
			}
			fmt.Fprintf(w, "%-8s fixtures refresh before %s for %s%s  (%s)\n", rf.Result, safe(rf.Before), safe(strings.Join(rf.Identities, ", ")), tag, safe(rf.Reason))
			if rf.Message != "" {
				fmt.Fprintf(w, "           %s\n", safe(rf.Message))
			}
			for _, st := range rf.Steps {
				writeStepLine(w, st)
			}
		}
	}
}
