package discover

import "proctor/internal/workcopy"

const (
	ShrinkMinimal     = "minimal"
	ShrinkBudgetSpent = "budget_spent"
	ShrinkStopped     = "stopped"
	ShrinkFlaky       = "flaky"
	ShrinkUnconfirmed = "unconfirmed"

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
	Truncated       string               `json:"truncated,omitempty" said:"app"`
	Families        []Family             `json:"families"`
	Executed        int                  `json:"executed"`
	Counterexamples []Counterexample     `json:"counterexamples"`
	Catalogue       []CatalogueEntry     `json:"catalogue,omitempty"`
	Faults          *FaultsOutcome       `json:"faults,omitempty"`
	Expectations    *ExpectationsOutcome `json:"expectations,omitempty"`
	Differential    *DifferentialOutcome `json:"differential,omitempty"`

	Checkpoints                []Checkpoint                `json:"checkpoints,omitempty"`
	Implications               []Implication               `json:"implications,omitempty"`
	ImplicationCounterexamples []ImplicationCounterexample `json:"implication_counterexamples,omitempty"`
	Sequences                  []Sequence                  `json:"sequences,omitempty"`
	SequenceCounterexamples    []SequenceCounterexample    `json:"sequence_counterexamples,omitempty"`
	Replayed                   []Replayed                  `json:"replayed,omitempty"`
	Promoted                   []Promoted                  `json:"promoted,omitempty"`

	Inconclusive []string `json:"inconclusive,omitempty" said:"app"`
	Stopped      string   `json:"stopped,omitempty" said:"app"`
	Leftovers    []string `json:"leftovers,omitempty" said:"app"`
	Summary      string   `json:"summary" said:"app"`
	ExitCode     int      `json:"exit_code"`

	hidden   []string
	dirty    string
	refused  int
	begun    bool
	violated bool
	sources  map[string]string
}

func (o *Outcome) Hidden() []string { return o.hidden }

func (o *Outcome) Sources() map[string]string { return o.sources }

type Generator struct {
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
	Unjudged  int `json:"unjudged"`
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
	Search
	Counts
	Seeds         []SeedCounts `json:"seeds"`
	MaxDiscard    *float64     `json:"max_discard,omitempty"`
	Required      []Required   `json:"required,omitempty"`
	Exercised     []string     `json:"exercised"`
	Observed      []Observed   `json:"observed,omitempty"`
	Discards      []Discard    `json:"discards,omitempty"`
	UnjudgedCases []Unjudged   `json:"unjudged_cases,omitempty"`
	RanCases      []RanCase    `json:"ran_cases,omitempty"`
	Unvaried      bool         `json:"unvaried,omitempty"`
	DurationMS    int64        `json:"duration_ms"`

	WrittenFailed []WrittenFailure `json:"written_failed,omitempty"`
}

type Required struct {
	Class     string     `json:"class"`
	Exercised bool       `json:"exercised"`
	Rows      int        `json:"rows"`
	Passed    int        `json:"passed"`
	Observed  []Observed `json:"observed,omitempty"`
}

type RanCase struct {
	Case   string `json:"case"`
	Result string `json:"result"`
	Row    string `json:"row"`
}

type WrittenFailure struct {
	Case string `json:"case"`
	Assertion
	Invariant string `json:"invariant,omitempty"`
}

type Discard struct {
	Case   string `json:"case"`
	Reason string `json:"reason" said:"app"`
}

type Assertion struct {
	Step            string `json:"step"`
	Kind            string `json:"kind"`
	Target          string `json:"target,omitempty" said:"app"`
	Claim           *int   `json:"claim,omitempty"`
	Message         string `json:"message,omitempty" said:"app"`
	AfterSkippedAct bool   `json:"after_skipped_act,omitempty"`
	shapes          *logShapes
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
	Reason   string `json:"reason,omitempty" said:"app"`
}

type Counterexample struct {
	Table          string    `json:"table"`
	Specification  string    `json:"specification"`
	Seed           int64     `json:"seed,omitempty"`
	Case           string    `json:"case"`
	Assertion      Assertion `json:"assertion"`
	OriginalSaid   string    `json:"original_message,omitempty" said:"app"`
	Invariant      string    `json:"invariant,omitempty"`
	Original       Row       `json:"original"`
	Shrunk         Row       `json:"shrunk"`
	Shrink         Shrink    `json:"shrink"`
	Also           []Also    `json:"also_failed,omitempty"`
	FoundShrinking string    `json:"found_while_shrinking,omitempty"`
	FailedWith
}
