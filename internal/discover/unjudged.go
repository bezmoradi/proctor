package discover

import (
	"fmt"

	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	runUnjudgedRow     = "add its row to the table and run proctor run to see whether the application or the environment is at fault"
	runUnjudgedSteps   = "run its steps as a scenario with proctor run to see whether the application or the environment is at fault"
	runUnjudgedCompare = "run its row against that side to see whether the build or its environment is at fault"
)

type Unjudged struct {
	Case   string   `json:"case"`
	Reason string   `json:"reason" said:"app"`
	Row    *Row     `json:"row,omitempty"`
	Steps  []string `json:"steps,omitempty"`
}

func unjudgedRow(rw *row, reason string) Unjudged {
	r := rw.report()
	return Unjudged{Case: rw.id, Reason: reason, Row: &r}
}

func firstUnjudged(list []Unjudged) string {
	return "gave neither a pass nor a failure, so the run says nothing about " + plural.Word(len(list), "it", "them") + "; the first, " + list[0].Case + ": " + list[0].Reason
}

func UnjudgedCount(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", unjudged %d", n)
}

func progressUnjudged(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d unjudged", n)
}
