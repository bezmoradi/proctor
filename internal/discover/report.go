package discover

import "proctor/internal/workcopy"

const (
	ShrinkMinimal     = "minimal"
	ShrinkBudgetSpent = "budget_spent"
	ShrinkStopped     = "stopped"

	Reproduces       = "reproduces"
	DoesNotReproduce = "does_not_reproduce"
	ReplayDiscarded  = "discarded"

	ResultNothingFound   = "no_counterexample"
	ResultCounterexample = "counterexample"
	ResultInconclusive   = "inconclusive"
	ResultError          = "error"
)

type Outcome struct {
	Prepare         *workcopy.Script     `json:"prepare,omitempty"`
	Logs            string               `json:"logs,omitempty"`
	Up              *workcopy.Script     `json:"up,omitempty"`
	Down            *workcopy.Script     `json:"down,omitempty"`
	LeftRunning     []string             `json:"left_running,omitempty"`
	Generator       Generator            `json:"generator"`
	Seeds           []int64              `json:"seeds"`
	Budget          *Budget              `json:"budget,omitempty"`
	Complete        bool                 `json:"complete"`
	Truncated       string               `json:"truncated,omitempty"`
	Families        []Family             `json:"families"`
	Executed        int                  `json:"executed"`
	Counterexamples []Counterexample     `json:"counterexamples"`
	Replayed        []Replayed           `json:"replayed,omitempty"`
	Promoted        []Promoted           `json:"promoted,omitempty"`
	Catalogue       []CatalogueEntry     `json:"catalogue,omitempty"`
	Faults          *FaultsOutcome       `json:"faults,omitempty"`
	Differential    *DifferentialOutcome `json:"differential,omitempty"`

	Checkpoints                []Checkpoint                `json:"checkpoints,omitempty"`
	Implications               []Implication               `json:"implications,omitempty"`
	ImplicationCounterexamples []ImplicationCounterexample `json:"implication_counterexamples,omitempty"`
	Sequences                  []Sequence                  `json:"sequences,omitempty"`
	SequenceCounterexamples    []SequenceCounterexample    `json:"sequence_counterexamples,omitempty"`
	SequenceReplayed           []SequenceReplayed          `json:"sequence_replayed,omitempty"`
	SequencePromoted           []SequencePromoted          `json:"sequence_promoted,omitempty"`

	Inconclusive []string `json:"inconclusive,omitempty"`
	Stopped      string   `json:"stopped,omitempty"`
	Leftovers    []string `json:"leftovers,omitempty"`
	Summary      string   `json:"summary"`
	ExitCode     int      `json:"exit_code"`

	hidden []string
	dirty  string
}

func (o *Outcome) Hidden() []string { return o.hidden }

type Generator struct {
	Version  int    `json:"version"`
	Campaign string `json:"campaign_sha256"`
}

type Budget struct {
	Cases  int    `json:"cases"`
	Wall   string `json:"wall"`
	Shrink int    `json:"shrink"`
}

type Counts struct {
	Requested int `json:"requested"`
	Generated int `json:"generated"`
	Duplicate int `json:"duplicate"`
	Discarded int `json:"discarded"`
	Executed  int `json:"executed"`
	Passed    int `json:"passed"`
	Failed    int `json:"failed"`
	NotRun    int `json:"not_run"`
}

type SeedCounts struct {
	Seed int64 `json:"seed"`
	Counts
}

type Family struct {
	Table         string `json:"table"`
	Specification string `json:"specification"`
	Counts
	Seeds      []SeedCounts `json:"seeds"`
	MaxDiscard *float64     `json:"max_discard,omitempty"`
	Required   []Required   `json:"required,omitempty"`
	Exercised  []string     `json:"exercised"`
	Discards   []Discard    `json:"discards,omitempty"`
}

type Required struct {
	Class     string `json:"class"`
	Exercised bool   `json:"exercised"`
}

type Discard struct {
	Case   string `json:"case"`
	Reason string `json:"reason"`
}

type Assertion struct {
	Step    string `json:"step"`
	Kind    string `json:"kind"`
	Target  string `json:"target,omitempty"`
	Message string `json:"message,omitempty"`
}

func (a Assertion) same(b Assertion) bool {
	return a.Step == b.Step && a.Kind == b.Kind && a.Target == b.Target
}

type Row struct {
	Row   string `json:"row"`
	Files []File `json:"files,omitempty"`
}

type File struct {
	Column  string   `json:"column"`
	Path    string   `json:"path"`
	Edits   []string `json:"edits,omitempty"`
	Content string   `json:"content"`
}

type Shrink struct {
	Result   string `json:"result"`
	Attempts int    `json:"attempts"`
	Reason   string `json:"reason,omitempty"`
}

type Counterexample struct {
	Table         string    `json:"table"`
	Specification string    `json:"specification"`
	Seed          int64     `json:"seed,omitempty"`
	Case          string    `json:"case"`
	Assertion     Assertion `json:"assertion"`
	Invariant     string    `json:"invariant,omitempty"`
	Original      Row       `json:"original"`
	Shrunk        Row       `json:"shrunk"`
	Shrink        Shrink    `json:"shrink"`
	Also          []string  `json:"also_failed,omitempty"`
}

type Replayed struct {
	Table     string     `json:"table"`
	Case      string     `json:"case"`
	Row       string     `json:"row"`
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Assertion *Assertion `json:"assertion,omitempty"`
}

type Promoted struct {
	Table  string   `json:"table"`
	Case   string   `json:"case"`
	File   string   `json:"file"`
	Copy   []string `json:"copy,omitempty"`
	Rerun  string   `json:"rerun"`
	Reason string   `json:"reason,omitempty"`
}
