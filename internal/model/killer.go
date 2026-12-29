package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Killer struct {
	Scenario string `json:"scenario"`
	Step     string `json:"step"`
	Check    string `json:"check,omitempty"`
}

const killerForm = "{ scenario: <id>, step: <id>, check: <key of expect> <path> }"

func (k *Killer) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		id, err := scalarText(n, "a scenario in killed_by")
		if err != nil {
			return err
		}
		*k = Killer{Scenario: id}
		return nil
	case yaml.MappingNode:
	default:
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: an entry of killed_by is a scenario's id, or %s, not %s", n.Line, killerForm, nodeKind(n))}}
	}
	var bad []string
	var out Killer
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, v := n.Content[i], n.Content[i+1]
		into, known := map[string]*string{"scenario": &out.Scenario, "step": &out.Step, "check": &out.Check}[key.Value]
		switch {
		case !known:
			bad = append(bad, fmt.Sprintf("line %d: unknown key %q; an entry of killed_by has only scenario, step and check", key.Line, key.Value))
		case v.Kind != yaml.ScalarNode || v.Tag != "!!str" || v.Value == "":
			bad = append(bad, fmt.Sprintf("line %d: %s must be text that isn't empty, not %s", v.Line, key.Value, nodeKind(v)))
		default:
			*into = v.Value
		}
	}
	if len(bad) == 0 && (out.Scenario == "" || out.Step == "") {
		bad = append(bad, fmt.Sprintf("line %d: scenario and step are required in %s; write the scenario's id alone when any of its steps may catch the mutant", n.Line, killerForm))
	}
	if len(bad) > 0 {
		return &yaml.TypeError{Errors: bad}
	}
	*k = out
	return nil
}

func (k Killer) MarshalJSON() ([]byte, error) {
	if k.Step == "" {
		return json.Marshal(k.Scenario)
	}
	type written Killer
	return json.Marshal(written(k))
}

func (k *Killer) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(data, []byte("{")) {
		type written Killer
		return json.Unmarshal(data, (*written)(k))
	}
	*k = Killer{}
	return json.Unmarshal(data, &k.Scenario)
}

func (k Killer) String() string {
	s := k.Scenario
	if k.Step != "" {
		s += " step " + k.Step
	}
	if k.Check != "" {
		s += ": " + k.Check
	}
	return s
}

func (k Killer) Covers(other Killer) bool {
	return k.Scenario == other.Scenario && (k.Step == "" || k.Step == other.Step && (k.Check == "" || k.Check == other.Check))
}

func KillerScenarios(ks []Killer) []string {
	var ids []string
	for _, k := range ks {
		if !slices.Contains(ids, k.Scenario) {
			ids = append(ids, k.Scenario)
		}
	}
	return ids
}

func KillerList(ks []Killer) string {
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = k.String()
	}
	return strings.Join(out, ", ")
}
