package protdiff

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/strictyaml"
)

type records struct {
	Source
	byOID map[string]*record
}

type record struct {
	err     error
	data    []byte
	doc     *strictyaml.Document
	spec    *specRecord
	binding *bindingRecord
	shape   *string
}

type bindingRecord struct{ raw map[string]any }

type specRecord struct {
	unparsed  bool
	entries   []specEntry
	typed     *model.Spec
	badTables bool
	spellings []model.Problem
}

type specEntry struct {
	named bool
	id    string
	text  *scenarioText
}

type scenarioText struct {
	node  *yaml.Node
	canon []byte
	err   error
}

func (t *scenarioText) write() {
	if t.node == nil {
		return
	}
	if t.canon, t.err = yaml.Marshal(stripPositions(t.node)); t.err != nil {
		t.err = fmt.Errorf("writing a scenario as YAML to compare it: %w", t.err)
	}
	t.node = nil
}

func (t *scenarioText) same(o *scenarioText) (bool, error) {
	if t == o {
		return true, nil
	}
	t.write()
	o.write()
	return bytes.Equal(t.canon, o.canon), errors.Join(t.err, o.err)
}

func (r *records) of(oid string) (*record, error) {
	rec := r.byOID[oid]
	if rec == nil {
		rec = &record{}
		r.byOID[oid] = rec
		rec.data, rec.err = r.Blob(oid)
	}
	return rec, rec.err
}

func (r *records) readAhead(protected []string, sides ...specSide) {
	type file struct {
		*record
		spec  bool
		sides int
	}
	var files []file
	at := map[string]int{}
	for _, side := range sides {
		for _, p := range protected {
			e, ok := side.tree[p]
			if !ok || !e.Regular() || !yamlFile(p) {
				continue
			}
			rec, err := r.of(e.OID)
			if err != nil {
				return
			}
			i, seen := at[e.OID]
			if !seen {
				i = len(files)
				at[e.OID] = i
				files = append(files, file{record: rec})
			}
			files[i].spec = files[i].spec || side.holds(p)
			files[i].sides++
		}
	}
	parallel.Each(len(files), func(i int) {
		f := files[i]
		f.asBinding()
		f.simShape()
		if f.spec {
			f.specification()
			if f.sides == 1 {
				for _, e := range f.specification().entries {
					e.text.write()
				}
			}
			f.doc = nil
		}
	})
}

func yamlFile(p string) bool {
	return strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml")
}

func (r *record) document() *strictyaml.Document {
	if r.doc == nil {
		r.doc = strictyaml.Read(r.data)
	}
	return r.doc
}

func (r *record) specification() *specRecord {
	if r.spec == nil {
		r.spec = readSpec(r.document())
	}
	return r.spec
}

func (r *record) simShape() string {
	if r.shape == nil {
		kind := ""
		if doc, err := r.document().Node(); err == nil {
			kind = simShape(doc)
		}
		r.shape = &kind
	}
	return *r.shape
}

func (r *record) asBinding() map[string]any {
	if r.binding == nil {
		r.binding = &bindingRecord{raw: readBinding(r.document())}
	}
	return r.binding.raw
}

func readSpec(file *strictyaml.Document) *specRecord {
	doc, err := file.Node()
	if err != nil {
		return &specRecord{unparsed: true}
	}
	s := &specRecord{}
	if seq := mappingValue(doc, "scenarios"); seq != nil && seq.Kind == yaml.SequenceNode {
		for _, sc := range seq.Content {
			e := specEntry{text: &scenarioText{node: sc}}
			if id := mappingValue(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{sc}}, "id"); id != nil && id.Kind == yaml.ScalarNode {
				e.named, e.id = true, id.Value
			}
			s.entries = append(s.entries, e)
		}
	}
	var spec model.Spec
	if file.Decode(&spec) == nil {
		s.typed = &spec
		s.badTables = len(spec.ExpandTables(strictyaml.DecodeNode)) > 0
		s.spellings = spec.CanonicalPaths()
	}
	return s
}

func readBinding(file *strictyaml.Document) map[string]any {
	var typed model.Binding
	if file.Decode(&typed) != nil {
		return nil
	}
	doc, err := file.Node()
	if err != nil {
		return nil
	}
	var raw map[string]any
	if doc.Decode(&raw) != nil || len(raw) == 0 {
		return nil
	}
	return raw
}
