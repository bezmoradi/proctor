package commands

import (
	"fmt"
	"io"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/proof"
)

type anotherResult struct {
	Found     bool         `json:"found"`
	With      []proofInput `json:"with,omitempty"`
	Gives     string       `json:"gives,omitempty"`
	Accepts   []proofInput `json:"accepts,omitempty"`
	OnlyThis  int          `json:"only_this"`
	Undecided int          `json:"undecided"`
	Why       string       `json:"why,omitempty"`
	Unnamed   []string     `json:"unnamed,omitempty"`
	named     bool
}

func newAnotherResult(a *proof.Another) *anotherResult {
	if a == nil {
		return nil
	}
	r := &anotherResult{Found: len(a.Accepts) > 0, With: proofInputs(a.Input), Gives: safe(a.Gives), Accepts: proofInputs(a.Accepts),
		OnlyThis: a.OnlyThis, Undecided: a.Undecided, Why: safe(a.Why), named: a.Said}
	for _, name := range a.Unsaid {
		r.Unnamed = append(r.Unnamed, safe(name))
	}
	return r
}

func writeAnotherResult(w io.Writer, a anotherResult) {
	fmt.Fprint(w, "  another result: ")
	unnamed := fmt.Sprintf("no rule of ensures names %s, so any value passes there\n", strings.Join(a.Unnamed, " or "))
	switch {
	case !a.named:
		fmt.Fprint(w, unnamed)
		return
	case a.Found:
		fmt.Fprint(w, "the rules of ensures accept this one too; if it is wrong, make them ask for more\n")
		writeBreak(w, "    ", "", a.With, a.Gives)
		fmt.Fprintf(w, "    accepted too: %s\n", listInputs(a.Accepts))
	case a.Why == "":
		fmt.Fprintf(w, "none; for the %s tried, the rules of ensures accept only what the function gives\n", plural.Count(a.OnlyThis, "input"))
	default:
		fmt.Fprintf(w, "Proctor can't tell %s\n", a.Why)
		if a.OnlyThis > 0 {
			fmt.Fprintf(w, "    for %s, the rules of ensures accept only what the function gives\n", plural.Count(a.OnlyThis, "other input"))
		}
	}
	if len(a.Unnamed) > 0 {
		fmt.Fprint(w, "    "+unnamed)
	}
}
