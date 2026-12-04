package commands

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"proctor/internal/runner"
)

var helpReasons = []struct{ reason, text string }{
	{runner.HelpEventually, "eventually passed after its first sample"},
	{runner.HelpSampled, "consistently or never passed on samples, TIME-05"},
}

const helpIDLimit = 5

func passesWithHelpText(list []runner.PassWithHelp) string {
	if len(list) == 0 {
		return ""
	}
	var scenarios []string
	var groups []string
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
		if len(ids) > 0 {
			groups = append(groups, shortList(ids, helpIDLimit)+" ("+r.text+")")
		}
	}
	noun := "passes"
	if len(scenarios) == 1 {
		noun = "pass"
	}
	return fmt.Sprintf("%d %s needed help, each still a PASS: %s", len(scenarios), noun, strings.Join(groups, "; "))
}

func writePassesWithHelp(w io.Writer, list []runner.PassWithHelp) {
	if text := passesWithHelpText(list); text != "" {
		fmt.Fprintln(w, safe(text))
	}
}
