package runner

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
)

func usesInstanceDir(cfg *model.Config, specs []SpecFile) bool {
	var parts []any
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		parts = append(parts, cfg.Drivers[name].Policy)
	}
	steps := append(append([]model.Step{}, cfg.Invariants...), cfg.Fixtures.List()...)
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			steps = append(steps, allSteps(sc)...)
		}
	}
	for _, st := range steps {
		parts = append(parts, st.With, st.Expect, st.ExpectOneOf, st.Retry)
	}
	data, err := json.Marshal(parts)
	if err != nil {
		return true
	}
	names, _ := refs.Names(string(data))
	return slices.Contains(names, expr.InstanceDir)
}

func makeInstanceDir(checkout string) (string, error) {
	tmp, real, err := lifecycle.TempFolder()
	if err != nil {
		return "", err
	}
	if checkout != "" {
		given, err := filepath.Abs(checkout)
		if err != nil {
			return "", err
		}
		root, err := filepath.EvalSymlinks(given)
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(root, real); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return "", fmt.Errorf("the temporary folder %s is inside the repository (%s); set TMPDIR to a folder outside it", tmp, given)
		}
	}
	return os.MkdirTemp(real, "proctor-instance-")
}
