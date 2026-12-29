package discover

import (
	"fmt"
	"strings"

	"proctor/internal/model"
)

const (
	CheckpointHeld         = "held"
	CheckpointCaught       = "caught"
	CheckpointInconclusive = "inconclusive"
	CheckpointNotRun       = "not_run"

	ImplicationExercised   = "exercised"
	ImplicationUnexercised = "unexercised"

	SequenceRan    = "ran"
	SequenceNotRun = "not_run"

	CatchStep      = "step"
	CatchInvariant = "invariant"
	CatchLog       = "app_log"
)

type Checkpoint struct {
	Scenario      string            `json:"scenario"`
	Specification string            `json:"specification"`
	Steps         int               `json:"steps"`
	Status        string            `json:"status"`
	Checked       []int             `json:"checked"`
	Discards      []PrefixDiscard   `json:"discards,omitempty"`
	Catches       []CheckpointCatch `json:"catches,omitempty"`
	Reason        string            `json:"reason,omitempty" said:"app"`
}

type PrefixDiscard struct {
	Step   int    `json:"step"`
	Reason string `json:"reason" said:"app"`
}

type CheckpointCatch struct {
	Step      int       `json:"step"`
	StepID    string    `json:"step_id"`
	Invariant string    `json:"invariant"`
	Assertion Assertion `json:"assertion"`
}

type Implication struct {
	ID       string   `json:"id"`
	On       string   `json:"on"`
	Status   string   `json:"status"`
	Facts    int      `json:"facts"`
	Applied  int      `json:"applied"`
	Held     int      `json:"held"`
	Failed   int      `json:"failed"`
	Problems []string `json:"problems,omitempty" said:"app"`
}

type ImplicationCounterexample struct {
	Implication string    `json:"implication"`
	On          string    `json:"on"`
	Scenario    string    `json:"scenario"`
	Table       string    `json:"table,omitempty"`
	Row         *Row      `json:"row,omitempty"`
	Step        string    `json:"step"`
	Assertion   Assertion `json:"assertion"`
	Also        []Also    `json:"also_failed,omitempty"`
	Others      []Failure `json:"other_failures,omitempty"`
}

type Sequence struct {
	ID            string `json:"id"`
	From          string `json:"from"`
	Specification string `json:"specification"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty" said:"app"`
	Search
	Counts
	Seeds         []SeedCounts `json:"seeds"`
	MustSee       []MustSee    `json:"must_see,omitempty"`
	Model         *ModelSearch `json:"model,omitempty"`
	Discards      []Discard    `json:"discards,omitempty"`
	UnjudgedCases []Unjudged   `json:"unjudged_cases,omitempty"`
}

type MustSee struct {
	On       string   `json:"on"`
	If       string   `json:"if"`
	Status   string   `json:"status"`
	Facts    int      `json:"facts"`
	Applied  int      `json:"applied"`
	Problems []string `json:"problems,omitempty" said:"app"`
}

type ModelSearch struct {
	States []StateSearch `json:"states"`
	Moves  []MoveSearch  `json:"moves"`
}

type StateSearch struct {
	State  string `json:"state"`
	Status string `json:"status"`
}

type MoveSearch struct {
	Operation string `json:"operation"`
	State     string `json:"state"`
	To        string `json:"to"`
	Status    string `json:"status"`
}

type SequenceCatch struct {
	Kind      string    `json:"kind"`
	Step      int       `json:"step"`
	Operation string    `json:"operation"`
	State     string    `json:"state,omitempty"`
	Move      string    `json:"move,omitempty"`
	Invariant string    `json:"invariant,omitempty"`
	Assertion Assertion `json:"assertion"`

	fromSkippedCleanup bool
}

func (c SequenceCatch) ownFailure() bool {
	return !c.Assertion.AfterSkippedAct && !c.fromSkippedCleanup
}

func (c SequenceCatch) Where() string {
	what := c.Operation
	switch {
	case c.Move == model.MoveRefused:
		what += " in state " + c.State + ", where it must be refused"
	case c.Move != "":
		what += " in state " + c.State + ", which it changes to " + c.Move
	}
	at := fmt.Sprintf("step %d (%s)", c.Step, what)
	switch c.Kind {
	case CatchInvariant:
		return "after " + at + ": invariant " + c.Invariant
	case CatchLog:
		return "after " + at + ": " + c.Assertion.Where()
	}
	return at
}

func (c SequenceCatch) key() string {
	at := c.Operation
	if c.Kind != CatchStep {
		at = c.Invariant
	}
	return strings.Join([]string{c.Kind, at, c.State, c.Assertion.identity()}, "\x00")
}

type SequenceCounterexample struct {
	Sequence       string        `json:"sequence"`
	From           string        `json:"from"`
	Specification  string        `json:"specification"`
	Seed           int64         `json:"seed,omitempty"`
	Case           string        `json:"case"`
	Catch          SequenceCatch `json:"catch"`
	OriginalSaid   string        `json:"original_message,omitempty" said:"app"`
	Original       []string      `json:"original"`
	Shrunk         []string      `json:"shrunk"`
	Shrink         Shrink        `json:"shrink"`
	Also           []Also        `json:"also_failed,omitempty"`
	FoundShrinking string        `json:"found_while_shrinking,omitempty"`

	Others         []SequenceCatch `json:"other_failures,omitempty"`
	SkippedCleanup []string        `json:"skipped_cleanup,omitempty"`
}
