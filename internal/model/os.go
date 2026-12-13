package model

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var releaseSystems = []string{"darwin", "linux"}

func OSValues(n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("os is a list of the systems the scenario runs on, such as [linux]")
	}
	if len(n.Content) == 0 {
		return nil, fmt.Errorf("os lists no system; name at least one, or leave os out so the scenario runs everywhere")
	}
	var out []string
	for i, v := range n.Content {
		if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
			return nil, fmt.Errorf("os[%d] is a system's name as text, one of %s", i, strings.Join(releaseSystems, ", "))
		}
		if !slices.Contains(releaseSystems, v.Value) {
			return nil, fmt.Errorf("os[%d] %q isn't a system Proctor is released for; use one of %s", i, v.Value, strings.Join(releaseSystems, ", "))
		}
		if slices.Contains(out, v.Value) {
			return nil, fmt.Errorf("os[%d] names %s again; list each system once", i, v.Value)
		}
		out = append(out, v.Value)
	}
	return out, nil
}

func (s *Scenario) OSListed() bool { return s.OS.Kind != 0 }

func (s *Scenario) RunsOn(system string) bool {
	if !s.OSListed() {
		return true
	}
	list, err := OSValues(&s.OS)
	return err == nil && slices.Contains(list, system)
}
