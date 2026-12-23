package simhttp

import (
	"sort"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"proctor/simulators/simyaml"
)

const MaxBodyPaths = fakerec.MaxWhere

func (r *Route) buildBodyPaths(n *yaml.Node) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode || len(n.Content) == 0 {
		return simyaml.NodeErrAt(n, "route %s: match.body_paths must map JSON paths, such as $.model or $.tools[*].name, to %s", r.ID, fakerec.OpsText)
	}
	if len(n.Content)/2 > MaxBodyPaths {
		return simyaml.NodeErrAt(n, "route %s: match.body_paths lists %d paths; at most %d", r.ID, len(n.Content)/2, MaxBodyPaths)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		p, err := fakerec.ParsePath(k.Value)
		if err != nil {
			return simyaml.NodeErrAt(k, "route %s: match.body_paths: %v", r.ID, err)
		}
		op, arg, at := "", v, "match.body_paths."+k.Value
		if v.Kind == yaml.MappingNode && len(v.Content) == 2 && (v.Content[0].Value == fakerec.OpMatches || v.Content[0].Value == fakerec.OpContains) {
			op, arg = v.Content[0].Value, v.Content[1]
			at += "." + op
		}
		var val any
		if op == fakerec.OpMatches {
			if arg.Kind != yaml.ScalarNode || arg.ShortTag() != "!!str" {
				return simyaml.NodeErrAt(arg, "route %s: match.body_paths.%s: matches takes an RE2 pattern as text", r.ID, k.Value)
			}
			val = arg.Value
		} else {
			if err := literalBody(arg, r.ID, at); err != nil {
				return err
			}
			if val, err = simyaml.NodeJSON(arg); err != nil {
				return err
			}
		}
		m, err := fakerec.NewMatch(p, op, val)
		if err != nil {
			return simyaml.NodeErrAt(arg, "route %s: match.body_paths.%v", r.ID, err)
		}
		r.bodyPaths = append(r.bodyPaths, m)
	}
	sort.Slice(r.bodyPaths, func(i, j int) bool { return r.bodyPaths[i].Path.String() < r.bodyPaths[j].Path.String() })
	return nil
}

func (r *Route) bodyPathsKey() []any {
	out := make([]any, 0, len(r.bodyPaths))
	for _, m := range r.bodyPaths {
		out = append(out, []any{m.Path.String(), m.Op, m.Value})
	}
	return out
}
