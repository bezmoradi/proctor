package model

type ProofFile struct {
	Proofs []Proof `yaml:"proofs"`
}

type Proof struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Function string   `yaml:"function"`
	Requires []string `yaml:"requires"`
	Ensures  []string `yaml:"ensures"`
	File     string   `yaml:"-"`
}
