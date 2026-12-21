package commands

import (
	"fmt"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/protdiff"
)

const suppressionsListed = 10

func gateSuppressions(ar *authReport, head, approved string, violate func(rule, format string, args ...any)) {
	if ar.ProtectedChanges == nil {
		return
	}
	added := append([]protdiff.Suppression{}, ar.ProtectedChanges.Suppressions()...)
	ar.Trust.SuppressionsAdded = added
	if len(added) == 0 || (approved != "" && approved == head) {
		return
	}
	places := make([]string, 0, len(added))
	for _, s := range added {
		places = append(places, suppressionPlace(s))
	}
	violate("INT-26", "the tested commit adds %s in application code (%s), each silencing a lint, type-check or static-analysis finding instead of fixing what it found; an authoritative run passes such a change only once a code owner approves it: fix each finding and remove the suppression, or have a code owner approve head %s, then the trusted job runs again with --approved-head %s", plural.Count(len(added), "suppression"), strings.Join(firstN(places, suppressionsListed), ", "), head, head)
}

func suppressionPlace(s protdiff.Suppression) string {
	return fmt.Sprintf("%s:%d", s.Path, s.Line)
}

const suppressionsApprovedNote = "added in application code, which the weakenings list; the run went ahead because the trusted job gave --approved-head for this head, as approved by a code owner"

func suppressionGateLines(ar *authReport) [][2]string {
	head := ar.Provenance.PRHead
	if head == "" {
		head = ar.Provenance.TestedCommit
	}
	t := ar.Trust
	if len(t.SuppressionsAdded) == 0 || t.ApprovedHead == nil || *t.ApprovedHead != head {
		return nil
	}
	return [][2]string{{"APPROVED", plural.Count(len(t.SuppressionsAdded), "suppression") + " of " + head + ": " + suppressionsApprovedNote}}
}
