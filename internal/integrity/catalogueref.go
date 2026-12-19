package integrity

import (
	"strings"

	"proctor/internal/model"
)

const (
	RefScenario  = "scenario"
	RefTable     = "table"
	RefTableCase = "table_case"
	RefInvariant = "invariant"
)

type CatalogueRefs struct {
	scenarios  map[string]*model.Scenario
	tables     map[string]*model.Table
	invariants map[string]bool
	cases      map[string][]string
}

func (r *Report) CatalogueRefs() CatalogueRefs {
	c := CatalogueRefs{scenarios: map[string]*model.Scenario{}, tables: map[string]*model.Table{}, invariants: map[string]bool{}, cases: map[string][]string{}}
	for _, sf := range r.Specs {
		for i := range sf.Spec.Tables {
			if t := &sf.Spec.Tables[i]; t.ID != "" {
				c.tables[t.ID] = t
			}
		}
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			c.scenarios[sc.ID] = sc
			if sc.Case != nil {
				c.cases[sc.Case.Table] = append(c.cases[sc.Case.Table], sc.ID)
			}
		}
	}
	if r.Config != nil {
		for _, st := range r.Config.Invariants {
			if st.ID != "" {
				c.invariants[st.ID] = true
			}
		}
	}
	return c
}

func (c CatalogueRefs) Classify(ref string) (kind string, ids []string) {
	if table, id, isCase := strings.Cut(ref, "/"); isCase {
		if sc, ok := c.scenarios[id]; ok && table != "" && sc.Case != nil && sc.Case.Table == table {
			return RefTableCase, []string{id}
		}
		return "", nil
	}
	if _, ok := c.tables[ref]; ok {
		return RefTable, c.cases[ref]
	}
	if _, ok := c.scenarios[ref]; ok {
		return RefScenario, []string{ref}
	}
	if c.invariants[ref] {
		return RefInvariant, nil
	}
	return "", nil
}
