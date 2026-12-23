package commands

import (
	"fmt"
	"io"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/discover"
)

func writeCatalogue(w io.Writer, entries []discover.CatalogueEntry) {
	if len(entries) > 0 {
		fmt.Fprintf(w, "\n  catalogue\n")
	}
	for _, en := range entries {
		fmt.Fprintf(w, "    %s %s: %s\n", strings.ToUpper(strings.ReplaceAll(en.Result, "_", " ")), safe(en.ID), safe(cutLine(en.Requirement)))
		for _, ch := range en.Checks {
			line := safe(ch.ID)
			if ch.Kind != "" {
				line += " (" + ch.Kind + ")"
			}
			line += ": " + strings.ReplaceAll(ch.Status, "_", " ")
			if ch.Case != "" {
				line += ", case " + safe(ch.Case)
			}
			if a := ch.Assertion; a != nil {
				line += ": " + safe(a.Where()) + ": " + safe(foundLine(*a))
			}
			if len(ch.Also) > 0 {
				line += "; also failed: " + plural.Word(len(ch.Also), "case ", "cases ") + safe(cutLine(strings.Join(alsoCases(ch.Also), ", ")))
			}
			if ch.Reason != "" {
				line += ": " + safe(cutLine(ch.Reason))
			}
			fmt.Fprintf(w, "      %s\n", line)
			writeFailedWith(w, "        ", ch.FailedWith)
		}
	}
}

func alsoCases(list []discover.Also) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Case
	}
	return out
}
