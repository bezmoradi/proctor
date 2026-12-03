package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

func usesInstanceDir(cfg *model.Config, specs []SpecFile) bool {
	var parts []any
	for _, name := range sortedKeys(cfg.Drivers) {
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
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}
	if checkout != "" {
		root, err := filepath.Abs(checkout)
		if err == nil {
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			if rel, err := filepath.Rel(root, tmp); err == nil && (rel == "." || filepath.IsLocal(rel)) {
				return "", fmt.Errorf("the temporary folder %s is inside the repository (%s); set TMPDIR to a folder outside it", tmp, root)
			}
		}
	}
	return os.MkdirTemp(tmp, "proctor-instance-")
}
