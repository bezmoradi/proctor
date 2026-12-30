package model

import "slices"

type ProofFile struct {
	Proofs []Proof `yaml:"proofs"`
}

type Proof struct {
	ID       string        `yaml:"id"`
	Name     string        `yaml:"name"`
	Function string        `yaml:"function"`
	Requires []string      `yaml:"requires"`
	Ensures  []string      `yaml:"ensures"`
	Refuses  []string      `yaml:"refuses"`
	Loops    []ProofLoop   `yaml:"loops"`
	Mutants  []ProofMutant `yaml:"mutants"`
	File     string        `yaml:"-"`
}

func (p Proof) Rules() []string {
	out := slices.Concat(p.Requires, p.Ensures, p.Refuses)
	for _, l := range p.Loops {
		out = append(append(out, l.Keeps...), l.Decreases)
	}
	return out
}

type ProofMutant struct {
	ID       string   `yaml:"id"`
	Title    string   `yaml:"title"`
	Edits    []Edit   `yaml:"edits"`
	KilledBy []string `yaml:"killed_by"`
	Harmless bool     `yaml:"harmless"`
}

type ProofLoop struct {
	Loop      string   `yaml:"loop"`
	Keeps     []string `yaml:"keeps"`
	Decreases string   `yaml:"decreases"`
}
