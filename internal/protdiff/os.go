package protdiff

import (
	"fmt"
	"slices"
	"strings"

	"proctor/internal/model"
)

const anySystem = "(any system)"

func osShown(sc *model.Scenario) (string, []string, bool) {
	if !sc.OSListed() {
		return anySystem, nil, true
	}
	list, err := model.OSValues(&sc.OS)
	if err != nil {
		return "", nil, false
	}
	return "[" + strings.Join(list, ", ") + "]", list, true
}

func compareOS(id string, b, h *model.Scenario) ([]Weakening, []ExpectationChange) {
	what, runs, it := "the scenario", "runs", "it"
	if h.Case != nil {
		id, what, runs, it = "table "+h.Case.Label(), "the table's rows", "run", "them"
	}
	bText, bList, bOK := osShown(b)
	hText, hList, hOK := osShown(h)
	switch {
	case !bOK || !hOK:
		if canonical(stripPositions(&b.OS)) == canonical(stripPositions(&h.OS)) {
			return nil, nil
		}
		return []Weakening{{Scenario: id, Kind: "not_analysed", Detail: "os changed, but one side's os isn't a list of systems Proctor is released for; validation refuses it (EXE-18); read the file diff"}}, nil
	case bText == hText:
		return nil, nil
	case !b.OSListed():
		return []Weakening{{Scenario: id, Kind: "os_narrowed",
			Detail: fmt.Sprintf("os %s added; %s now %s only there, and a run on any other system leaves %s NOT_RUN (os_not_listed)", hText, what, runs, it)}}, nil
	}
	var lost []string
	for _, v := range bList {
		if h.OSListed() && !slices.Contains(hList, v) {
			lost = append(lost, v)
		}
	}
	if len(lost) > 0 {
		return []Weakening{{Scenario: id, Kind: "os_narrowed",
			Detail: fmt.Sprintf("os %s became %s; %s no longer %s on %s, where a run leaves %s NOT_RUN (os_not_listed)", bText, hText, what, runs, strings.Join(lost, " or "), it)}}, nil
	}
	return nil, []ExpectationChange{{Scenario: id, What: "os", From: bText, To: hText}}
}
