package runner

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

type usage struct {
	identities []string
	variants   [][2]string
	values     [][2]string
	secrets    []string
}

func usageOf(cfg *model.Config, specs []SpecFile) *usage {
	identities, secrets := map[string]bool{}, map[string]bool{}
	variants, values := map[[2]string]bool{}, map[[2]string]bool{}
	note := func(name string) {
		if h, err := expr.ParseHMAC(name); err == nil && expr.IsHMAC(name) {
			secrets[h.Secret] = true
		}
		if refs.ValidSecret(name) {
			secrets[refs.SecretName(name)] = true
			return
		}
		identity, value, ok := strings.CutLast(name, ".")
		if _, declared := cfg.Identities[identity]; ok && declared && value != "" && name != expr.RunID {
			values[[2]string{identity, value}] = true
		}
	}
	look := func(steps []model.Step) {
		for i := range steps {
			st := &steps[i]
			for _, id := range cfg.IdentitiesOf(st) {
				identities[id.Name] = true
			}
			if st.Identity != "" && st.Variant != "" {
				variants[[2]string{st.Identity, st.Variant}] = true
			}
			for _, v := range []any{st.With, st.Expect, st.ExpectOneOf, st.Retry} {
				for _, name := range refsIn(v) {
					note(name)
				}
			}
		}
	}
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for i := range f.Spec.Scenarios {
			sc := &f.Spec.Scenarios[i]
			for _, steps := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
				look(steps)
			}
		}
	}
	look(cfg.Invariants)
	look(cfg.Fixtures.List())
	return &usage{identities: slices.Sorted(maps.Keys(identities)), variants: sortedPairs(variants), values: sortedPairs(values), secrets: slices.Sorted(maps.Keys(secrets))}
}

func sortedPairs(set map[[2]string]bool) [][2]string {
	return slices.SortedFunc(maps.Keys(set), func(a, b [2]string) int {
		return cmp.Or(strings.Compare(a[0], b[0]), strings.Compare(a[1], b[1]))
	})
}
