package discover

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
)

type Checkpoint struct {
	Scenario      string            `json:"scenario"`
	Specification string            `json:"specification"`
	Steps         int               `json:"steps"`
	Status        string            `json:"status"`
	Checked       []int             `json:"checked"`
	Discards      []PrefixDiscard   `json:"discards,omitempty"`
	Catches       []CheckpointCatch `json:"catches,omitempty"`
	Reason        string            `json:"reason,omitempty"`
}

type PrefixDiscard struct {
	Step   int    `json:"step"`
	Reason string `json:"reason"`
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
	Problems []string `json:"problems,omitempty"`
}

type ImplicationCounterexample struct {
	Implication string    `json:"implication"`
	On          string    `json:"on"`
	Scenario    string    `json:"scenario"`
	Table       string    `json:"table,omitempty"`
	Row         *Row      `json:"row,omitempty"`
	Step        string    `json:"step"`
	Assertion   Assertion `json:"assertion"`
	Also        []string  `json:"also_failed,omitempty"`
}

type Sequence struct {
	ID            string `json:"id"`
	From          string `json:"from"`
	Specification string `json:"specification"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	Counts
	Seeds    []SeedCounts `json:"seeds"`
	Discards []Discard    `json:"discards,omitempty"`
}

type SequenceCatch struct {
	Kind      string    `json:"kind"`
	Step      int       `json:"step"`
	Operation string    `json:"operation"`
	Invariant string    `json:"invariant,omitempty"`
	Assertion Assertion `json:"assertion"`
}

func (c SequenceCatch) same(d SequenceCatch) bool {
	if c.Kind != d.Kind || c.Assertion.Kind != d.Assertion.Kind || c.Assertion.Target != d.Assertion.Target {
		return false
	}
	if c.Kind == CatchInvariant {
		return c.Invariant == d.Invariant
	}
	return c.Operation == d.Operation
}

type SequenceCounterexample struct {
	Sequence      string        `json:"sequence"`
	From          string        `json:"from"`
	Specification string        `json:"specification"`
	Seed          int64         `json:"seed,omitempty"`
	Case          string        `json:"case"`
	Catch         SequenceCatch `json:"catch"`
	Original      []string      `json:"original"`
	Shrunk        []string      `json:"shrunk"`
	Shrink        Shrink        `json:"shrink"`
	Also          []string      `json:"also_failed,omitempty"`
}

type SequenceReplayed struct {
	Sequence string         `json:"sequence"`
	Case     string         `json:"case"`
	Steps    string         `json:"steps"`
	Status   string         `json:"status"`
	Reason   string         `json:"reason,omitempty"`
	Catch    *SequenceCatch `json:"catch,omitempty"`
}

type SequencePromoted struct {
	Sequence string   `json:"sequence"`
	Case     string   `json:"case"`
	File     string   `json:"file"`
	Rerun    string   `json:"rerun"`
	Reason   string   `json:"reason,omitempty"`
	Findings []string `json:"findings,omitempty"`
}
