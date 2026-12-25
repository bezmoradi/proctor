package commands

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/runner"
)

var helpGroups = []struct {
	reasons []string
	text    string
}{
	{[]string{runner.HelpEventually}, "an eventually step passed on a later sample, not its first"},
	{[]string{runner.HelpSampled}, "a consistently or never step checked only its samples, TIME-05"},
	{[]string{runner.HelpEventually, runner.HelpSampled}, "both"},
}

const helpIDLimit = 5

func passesWithHelpText(list []runner.PassWithHelp) []string {
	var out []string
	for _, text := range []string{
		sampledPasses(list),
		weakPasses(list, runner.HelpLate, "came after its window", "came after their window", func(p runner.PassWithHelp) string {
			return fmt.Sprintf("after %s of within %s", briefDuration(p.PassedAfterMS), briefDuration(p.WindowMS))
		}),
		weakPasses(list, runner.HelpThinned, "took fewer samples than its step asks for, because reads were slow", "took fewer samples than their steps ask for, because reads were slow", func(p runner.PassWithHelp) string {
			return fmt.Sprintf("%d of %d samples", p.Samples, p.SamplesDue)
		}),
	} {
		if text != "" {
			out = append(out, text)
		}
	}
	return out
}

func weakPasses(list []runner.PassWithHelp, reason, one, many string, how func(runner.PassWithHelp) string) string {
	var steps []string
	for _, p := range list {
		if p.Reason == reason {
			steps = append(steps, fmt.Sprintf("%s %s (%s)", p.ID, p.Step, how(p)))
		}
	}
	if len(steps) == 0 {
		return ""
	}
	return fmt.Sprintf("%d %s %s: %s", len(steps), plural.Word(len(steps), "pass", "passes"), plural.Word(len(steps), one, many), shortList(steps, helpIDLimit))
}

func briefDuration(ms float64) string {
	return duration.Format(time.Duration(ms * float64(time.Millisecond)).Round(time.Millisecond))
}

func sampledPasses(list []runner.PassWithHelp) string {
	var scenarios []string
	reasons := map[string][]string{}
	for _, p := range list {
		if p.Reason != runner.HelpEventually && p.Reason != runner.HelpSampled {
			continue
		}
		if !slices.Contains(scenarios, p.ID) {
			scenarios = append(scenarios, p.ID)
		}
		if !slices.Contains(reasons[p.ID], p.Reason) {
			reasons[p.ID] = append(reasons[p.ID], p.Reason)
		}
	}
	if len(scenarios) == 0 {
		return ""
	}
	var groups []string
	budget := helpIDLimit
	for _, g := range helpGroups {
		var ids []string
		for _, id := range scenarios {
			if len(reasons[id]) == len(g.reasons) && !slices.ContainsFunc(g.reasons, func(r string) bool { return !slices.Contains(reasons[id], r) }) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		shown := min(len(ids), budget)
		budget -= shown
		if shown == 0 {
			groups = append(groups, fmt.Sprintf("%d more (%s)", len(ids), g.text))
		} else {
			groups = append(groups, shortList(ids, shown)+" ("+g.text+")")
		}
	}
	n := len(scenarios)
	return fmt.Sprintf("%d %s relied on sampling, each still a PASS: %s; the report's summary.passes_with_help lists each step", n, plural.Word(n, "pass", "passes"), strings.Join(groups, "; "))
}

func writePassesWithHelp(w io.Writer, list []runner.PassWithHelp) {
	for _, text := range passesWithHelpText(list) {
		fmt.Fprintln(w, safe(text))
	}
}

func shortList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}
