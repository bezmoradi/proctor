package commands

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"proctor/internal/runner"
)

var helpReasons = []struct{ reason, text string }{
	{runner.HelpEventually, "an eventually step passed on a later sample, not its first"},
	{runner.HelpSampled, "a consistently or never step checked only its samples, TIME-05"},
}

const helpIDLimit = 5

func passesWithHelpText(list []runner.PassWithHelp) (string, bool) {
	if len(list) == 0 {
		return "", false
	}
	var scenarios []string
	var groups []string
	budget, cut := helpIDLimit, false
	for _, r := range helpReasons {
		var ids []string
		for _, p := range list {
			if !slices.Contains(scenarios, p.ID) {
				scenarios = append(scenarios, p.ID)
			}
			if p.Reason == r.reason && !slices.Contains(ids, p.ID) {
				ids = append(ids, p.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		shown := min(len(ids), budget)
		budget -= shown
		switch {
		case shown == 0:
			groups = append(groups, fmt.Sprintf("%d more (%s)", len(ids), r.text))
			cut = true
		default:
			groups = append(groups, shortList(ids, shown)+" ("+r.text+")")
			cut = cut || shown < len(ids)
		}
	}
	noun := "passes"
	if len(scenarios) == 1 {
		noun = "pass"
	}
	return fmt.Sprintf("%d %s relied on sampling, each still a PASS: %s", len(scenarios), noun, strings.Join(groups, "; ")), cut
}

func writePassesWithHelp(w io.Writer, list []runner.PassWithHelp) {
	text, cut := passesWithHelpText(list)
	if text == "" {
		return
	}
	if cut {
		text += "; the report's summary.passes_with_help, in run --json or --report FILE, lists every one"
	}
	fmt.Fprintln(w, safe(text))
}

func shortList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}
