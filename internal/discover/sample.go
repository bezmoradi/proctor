package discover

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"proctor/internal/integrity"
)

type Sample struct {
	Files  map[string][]byte
	Tables map[string]string
}

func Samples(src integrity.Source, rep *integrity.Report) (*Sample, error) {
	c := rep.Discovery
	out := &Sample{Files: map[string][]byte{}, Tables: map[string]string{}}
	if c == nil || len(c.Cases) == 0 || len(c.Seeds) == 0 {
		return out, nil
	}
	e := &engine{p: &Plan{Campaign: c, ConfigPath: rep.ConfigPath}, out: &Outcome{}, from: src, root: rep.ProtectedRoot, tables: map[string]*tableRef{}}
	for _, sf := range rep.Specs {
		for i := range sf.Spec.Tables {
			if t := &sf.Spec.Tables[i]; t.ID != "" {
				e.tables[t.ID] = &tableRef{spec: sf.Path, table: t}
			}
		}
	}
	fams, err := e.families()
	if err != nil {
		return nil, err
	}
	seed := c.Seeds[0]
	next := 0
	for _, f := range fams {
		g := newGen(seed, f.cfg.Table)
		targets := make([][]func(*gen) value, len(f.cols))
		n := 1
		for i, col := range f.cols {
			targets[i] = append(col.targets(g, len(col.hints)), col.controlTargets()...)
			n = max(n, len(targets[i]))
		}
		rows := make([]*row, 0, n)
		for k := range n {
			vals := make([]value, len(f.cols))
			for i, col := range f.cols {
				if k < len(targets[i]) {
					vals[i] = targets[i][k](g)
				} else {
					vals[i] = col.random(g)
				}
			}
			next++
			rw, err := e.build(f, fmt.Sprintf("gen-%d-%d", seed, next), seed, vals)
			if err != nil {
				return nil, err
			}
			for i, col := range f.cols {
				if col.file != nil {
					rw.node.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: col.file.from}
					continue
				}
				if _, err := col.cell(vals[i], "", true); err != nil {
					return nil, fmt.Errorf("table %s case %s: %w", f.cfg.Table, rw.id, err)
				}
			}
			rows = append(rows, rw)
		}
		ref := *f.ref
		if data, ok := out.Files[ref.spec]; ok {
			ref.raw = data
		}
		data, err := specWith(&ref, rows)
		if err != nil {
			return nil, err
		}
		out.Files[ref.spec] = data
		out.Tables[f.cfg.Table] = ref.spec
	}
	return out, nil
}

func (c *column) controlTargets() []func(*gen) value {
	text, items := c.dom.Text, 0
	if l := c.dom.List; l != nil && *l.Max > 0 {
		text, items = l.Of.Text, max(1, *l.Min)
	}
	if text == nil || *text.Max == 0 || !slices.Contains(text.Classes, classControl) {
		return nil
	}
	var out []func(*gen) value
	for chars := range slices.Chunk(controlChars(), *text.Max) {
		chars = slices.Clone(chars)
		for i := 0; len(chars) < *text.Min; i++ {
			chars = append(chars, chars[i])
		}
		v := value{text: chars}
		if items > 0 {
			v = value{items: slices.Repeat([]value{v}, items)}
		}
		out = append(out, func(*gen) value { return v })
	}
	return out
}

func SampleSource(src integrity.Source, s *Sample) (integrity.Source, error) {
	return integrity.Overlay(src, s.Files)
}
