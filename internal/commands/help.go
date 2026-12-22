package commands

import (
	"fmt"
	"io"
	"slices"
	"strings"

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

func passesWithHelpText(list []runner.PassWithHelp) string {
	if len(list) == 0 {
		return ""
	}
	var scenarios []string
	reasons := map[string][]string{}
	for _, p := range list {
		if !slices.Contains(scenarios, p.ID) {
			scenarios = append(scenarios, p.ID)
		}
		if !slices.Contains(reasons[p.ID], p.Reason) {
			reasons[p.ID] = append(reasons[p.ID], p.Reason)
		}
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
	if text := passesWithHelpText(list); text != "" {
		fmt.Fprintln(w, safe(text))
	}
}

func shortList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}
