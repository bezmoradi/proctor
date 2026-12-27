package runner

import (
	"slices"

	"proctor/internal/integrity"
	"proctor/internal/model"
)

type tableAt struct {
	path, key string
}

func tableRows(specs []SpecFile) map[tableAt][]model.Scenario {
	out := map[tableAt][]model.Scenario{}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			if sc.Case != nil {
				at := tableAt{f.Path, sc.Case.Key}
				out[at] = append(out[at], sc)
			}
		}
	}
	return out
}

func rowAt(rows []model.Scenario, id string) int {
	return slices.IndexFunc(rows, func(sc model.Scenario) bool { return sc.ID == id })
}

func wholeTables(specs, whole []SpecFile) (judged []integrity.SpecFile, unrun []SpecFile) {
	full, running := tableRows(whole), tableRows(specs)
	described := map[tableAt]bool{}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		mine := tableRows([]SpecFile{f})
		spec, leftOut, seen := *f.Spec, map[string]bool{}, map[tableAt]bool{}
		spec.Scenarios = nil
		for _, sc := range f.Spec.Scenarios {
			if sc.Case == nil {
				spec.Scenarios = append(spec.Scenarios, sc)
				continue
			}
			at := tableAt{f.Path, sc.Case.Key}
			if seen[at] {
				continue
			}
			seen[at] = true
			rows, all := mine[at], full[at]
			if slices.ContainsFunc(rows, func(row model.Scenario) bool { return rowAt(all, row.ID) < 0 }) {
				spec.Scenarios = append(spec.Scenarios, rows...)
				continue
			}
			var rest []model.Scenario
			for _, row := range all {
				if i := rowAt(rows, row.ID); i >= 0 {
					row = rows[i]
				} else {
					leftOut[row.ID] = true
				}
				if rowAt(running[at], row.ID) < 0 {
					rest = append(rest, row)
				}
				spec.Scenarios = append(spec.Scenarios, row)
			}
			if len(rest) > 0 && !described[at] {
				described[at] = true
				unrun = append(unrun, SpecFile{Path: f.Path, Spec: &model.Spec{Scenarios: rest}})
			}
		}
		judged = append(judged, integrity.SpecFile{Path: f.Path, Spec: &spec, LeftOut: leftOut})
	}
	return judged, unrun
}
