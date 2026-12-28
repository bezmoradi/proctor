package model

import (
	"slices"

	"go.yaml.in/yaml/v3"
)

const (
	DiscoveryVersion     = 1
	MaxDiscoverySeeds    = 16
	MaxDiscoveryCases    = 10000
	MaxDiscoveryShrink   = 10000
	ShrinkConfirmRuns    = 5
	MinDiscoveryShrink   = 1 + ShrinkConfirmRuns + 1
	MaxTextDomainLength  = 1 << 20
	MaxEnumValues        = 1000
	MaxFileEdits         = 10
	MaxListLength        = 1000
	MaxSequenceOps       = 50
	MaxSequenceLength    = 50
	MaxFaultScenarios    = 100
	MaxDifferentialPaths = 50
)

var TextClasses = []string{"ascii", "unicode", "control", "spaces"}

const (
	FaultExpectPass = "pass"
	FaultExpectFail = "fail"
)

type Discovery struct {
	Version      int              `yaml:"version"`
	Seeds        []int64          `yaml:"seeds"`
	Budget       *DiscoveryBudget `yaml:"budget"`
	Cases        []CaseFamily     `yaml:"cases"`
	Checkpoints  []string         `yaml:"checkpoints"`
	Implications []Implication    `yaml:"implications"`
	Sequences    []Sequence       `yaml:"sequences"`
	Faults       []Fault          `yaml:"faults"`
	Expectations []string         `yaml:"expectations"`
	Differential *Differential    `yaml:"differential"`
	Catalogue    []CatalogueEntry `yaml:"catalogue"`
}

type DiscoveryBudget struct {
	Cases  *int   `yaml:"cases"`
	Wall   string `yaml:"wall" strictyaml:"duration"`
	Shrink *int   `yaml:"shrink"`
}

type CaseFamily struct {
	Table      string            `yaml:"table"`
	Domains    map[string]Domain `yaml:"domains"`
	Required   []string          `yaml:"required"`
	MaxDiscard *float64          `yaml:"max_discard"`
}

type Domain struct {
	Text *TextDomain `yaml:"text"`
	Int  *IntDomain  `yaml:"int"`
	Enum *EnumDomain `yaml:"enum"`
	File *FileDomain `yaml:"file"`
	List *ListDomain `yaml:"list"`
}

type ListDomain struct {
	Of  *Domain `yaml:"of"`
	Min *int    `yaml:"min"`
	Max *int    `yaml:"max"`
}

type TextDomain struct {
	Min     *int     `yaml:"min"`
	Max     *int     `yaml:"max"`
	Classes []string `yaml:"classes"`
}

type IntDomain struct {
	Min        *int64  `yaml:"min"`
	Max        *int64  `yaml:"max"`
	Boundaries []int64 `yaml:"boundaries"`
}

type EnumDomain struct {
	Values []yaml.Node `yaml:"values"`
}

type FileDomain struct {
	From  string `yaml:"from"`
	Edits *int   `yaml:"edits"`
}

func (d Domain) Kinds() []string {
	var out []string
	if d.Text != nil {
		out = append(out, "text")
	}
	if d.Int != nil {
		out = append(out, "int")
	}
	if d.Enum != nil {
		out = append(out, "enum")
	}
	if d.File != nil {
		out = append(out, "file")
	}
	if d.List != nil {
		out = append(out, "list")
	}
	return out
}

func (d Domain) Classes(column string) []string {
	var names []string
	switch {
	case d.Int != nil:
		names = []string{"min", "max"}
		if len(d.Int.Boundaries) > 0 {
			names = append(names, "boundaries")
		}
	case d.Text != nil:
		if d.Text.Min != nil && *d.Text.Min == 0 {
			names = append(names, "empty")
		}
		names = append(names, "min", "max")
		for _, c := range d.Text.Classes {
			if slices.Contains(TextClasses, c) && !slices.Contains(names, c) {
				names = append(names, c)
			}
		}
	case d.Enum != nil:
		names = []string{"each"}
	case d.File != nil:
		names = []string{"edited"}
	case d.List != nil:
		if d.List.Min != nil && *d.List.Min == 0 {
			names = append(names, "empty")
		}
		names = append(names, "min", "max", "duplicates")
	}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = column + "." + n
	}
	return out
}

type Implication struct {
	ID   string    `yaml:"id"`
	On   string    `yaml:"on"`
	If   yaml.Node `yaml:"if"`
	Then *Expect   `yaml:"then"`
}

type Sequence struct {
	ID         string                       `yaml:"id"`
	From       string                       `yaml:"from"`
	Operations []string                     `yaml:"operations"`
	Length     *SequenceLength              `yaml:"length"`
	Arguments  map[string]map[string]string `yaml:"arguments"`
	Domains    map[string]Domain            `yaml:"domains"`
	MustSee    []MustSee                    `yaml:"must_see"`
	Model      *SequenceModel               `yaml:"model"`
}

type MustSee struct {
	On string    `yaml:"on"`
	If yaml.Node `yaml:"if"`
}

const (
	ModelKey   = "key"
	ModelValue = "value"
)

const MoveRefused = "refused"

type SequenceModel struct {
	Writes  []string                     `yaml:"writes"`
	Deletes []string                     `yaml:"deletes"`
	States  []string                     `yaml:"states"`
	Start   string                       `yaml:"start"`
	Moves   map[string]map[string]string `yaml:"moves"`
	Refused *Expect                      `yaml:"refused"`
	Reads   map[string]ModelRead         `yaml:"reads"`
}

func (m *SequenceModel) HasStates() bool {
	return m != nil && (m.States != nil || m.Start != "" || m.Moves != nil || m.Refused != nil)
}

type ModelRead struct {
	Fact   string    `yaml:"fact"`
	Absent yaml.Node `yaml:"absent"`
}

type SequenceLength struct {
	Min int `yaml:"min"`
	Max int `yaml:"max"`
}

type Fault struct {
	ID        string    `yaml:"id"`
	Driver    string    `yaml:"driver"`
	Fail      yaml.Node `yaml:"fail"`
	Respond   yaml.Node `yaml:"respond"`
	Scenarios []string  `yaml:"scenarios"`
	Expect    string    `yaml:"expect"`
}

type Differential struct {
	Reference *DifferentialReference `yaml:"reference"`
	Compare   []string               `yaml:"compare"`
	Cases     []string               `yaml:"cases"`
}

type DifferentialReference struct {
	EnvironmentVar map[string]string `yaml:"environment_var"`
}

type CatalogueEntry struct {
	ID          string   `yaml:"id"`
	Requirement string   `yaml:"requirement"`
	CheckedBy   []string `yaml:"checked_by"`
}
