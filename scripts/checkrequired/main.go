package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	workflowsDir    = ".github/workflows"
	rulesetPath     = ".github/rulesets/main.json"
	actionsApp      = 15368
	defaultBranch   = "main"
	alwaysCondition = "always()"
)

var (
	prEvents      = []string{"pull_request", "pull_request_target"}
	neededTypes   = []string{"opened", "synchronize", "reopened"}
	matrixRef     = regexp.MustCompile(`\$\{\{\s*matrix\.([A-Za-z0-9_-]+)\s*\}\}`)
	anyExpression = regexp.MustCompile(`\$\{\{`)
)

type report struct {
	problems []string
}

func (r *report) add(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

func main() {
	var r report
	reported := map[string][]string{}
	files, err := workflowFiles()
	if err != nil {
		fmt.Fprintf(os.Stderr, "checkrequired: %v\n", err)
		os.Exit(2)
	}
	for _, file := range files {
		if err := readWorkflow(file, reported, &r); err != nil {
			fmt.Fprintf(os.Stderr, "checkrequired: %s: %v\n", file, err)
			os.Exit(2)
		}
	}
	required, err := requiredChecks(&r)
	if err != nil {
		fmt.Fprintf(os.Stderr, "checkrequired: %s: %v\n", rulesetPath, err)
		os.Exit(2)
	}
	for _, name := range sortedKeys(reported) {
		where := reported[name]
		if len(where) > 1 {
			r.add("%q is reported by %d jobs (%s), so either one could pass the required check for both; give each job its own name", name, len(where), strings.Join(where, ", "))
		}
		if !required[name] {
			r.add("%s reports %q on pull requests, which isn't a required check in %s, so the pull request can merge while it fails; add {\"context\": %q, \"integration_id\": %d}", where[0], name, rulesetPath, name, actionsApp)
		}
	}
	for _, name := range sortedKeys(required) {
		if _, ok := reported[name]; !ok {
			r.add("%s requires %q, which no job that runs on pull requests reports, so every pull request would wait for it; remove it or name a job so", rulesetPath, name)
		}
	}
	if len(r.problems) > 0 {
		sort.Strings(r.problems)
		for _, p := range r.problems {
			fmt.Println(p)
		}
		what := "problems"
		if len(r.problems) == 1 {
			what = "problem"
		}
		fmt.Printf("checkrequired: %d %s: every job that runs on a pull request into %s must be a required check, and must run on every one\n", len(r.problems), what, defaultBranch)
		os.Exit(1)
	}
	fmt.Printf("Required checks: the %d jobs that run on pull requests are each a required check in %s, and run on every pull request into %s.\n", len(reported), rulesetPath, defaultBranch)
}

func workflowFiles() ([]string, error) {
	var files []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		found, err := filepath.Glob(filepath.Join(workflowsDir, pattern))
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no workflows in %s; run it from the repository root", workflowsDir)
	}
	sort.Strings(files)
	return files, nil
}

func readWorkflow(file string, reported map[string][]string, r *report) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	triggers, err := prTriggers(doc["on"])
	if err != nil {
		return err
	}
	if len(triggers) == 0 {
		return nil
	}
	for _, event := range sortedKeys(triggers) {
		checkFilters(file, event, triggers[event], r)
	}
	jobs, ok := doc["jobs"].(map[string]any)
	if !ok {
		return fmt.Errorf("jobs isn't a mapping")
	}
	for _, id := range sortedKeys(jobs) {
		job, ok := jobs[id].(map[string]any)
		if !ok {
			return fmt.Errorf("job %s isn't a mapping", id)
		}
		where := file + ": job " + id
		if cond, has := job["if"]; has && !isAlways(cond) {
			r.add("%s runs only if %v; GitHub counts a skipped required check as passed, so a job that runs on pull requests may have no if but %s", where, cond, alwaysCondition)
		}
		if _, has := job["uses"]; has {
			r.add("%s calls a reusable workflow, whose check names this check can't work out; run its steps in the job itself", where)
			continue
		}
		names, err := checkNames(id, job)
		if err != nil {
			r.add("%s: %v", where, err)
			continue
		}
		for _, name := range names {
			reported[name] = append(reported[name], where)
		}
	}
	return nil
}

func prTriggers(on any) (map[string]any, error) {
	out := map[string]any{}
	switch on := on.(type) {
	case string:
		if slices.Contains(prEvents, on) {
			out[on] = nil
		}
	case []any:
		for _, e := range on {
			if s, ok := e.(string); ok && slices.Contains(prEvents, s) {
				out[s] = nil
			}
		}
	case map[string]any:
		for _, e := range prEvents {
			if f, ok := on[e]; ok {
				out[e] = f
			}
		}
	default:
		return nil, fmt.Errorf("on is neither an event, a list nor a mapping")
	}
	return out, nil
}

func checkFilters(file, event string, filters any, r *report) {
	if filters == nil {
		return
	}
	f, ok := filters.(map[string]any)
	if !ok {
		r.add("%s: %s's filters aren't a mapping", file, event)
		return
	}
	for _, key := range []string{"paths", "paths-ignore", "branches-ignore"} {
		if _, has := f[key]; has {
			r.add("%s: %s has %s, which can leave a pull request into %s without the workflow's checks, and a required check that never reports blocks it; remove it", file, event, key, defaultBranch)
		}
	}
	if b, has := f["branches"]; has {
		names := texts(b)
		if !slices.Contains(names, defaultBranch) {
			r.add("%s: %s's branches don't name %s, so a pull request into %s doesn't start the workflow", file, event, defaultBranch, defaultBranch)
		}
		for _, n := range names {
			if strings.HasPrefix(n, "!") {
				r.add("%s: %s's branches hold the pattern %q, which can leave %s out after it is named; name the branches without !", file, event, n, defaultBranch)
			}
		}
	}
	if t, has := f["types"]; has {
		given := texts(t)
		for _, want := range neededTypes {
			if !slices.Contains(given, want) {
				r.add("%s: %s's types leave out %s, so a pull request's check reports for an older push or not at all; add it", file, event, want)
			}
		}
	}
}

func isAlways(cond any) bool {
	s, ok := cond.(string)
	if !ok {
		return false
	}
	s = strings.TrimSpace(s)
	if inner, found := strings.CutPrefix(s, "${{"); found {
		if inner, found = strings.CutSuffix(inner, "}}"); found {
			s = strings.TrimSpace(inner)
		}
	}
	return s == alwaysCondition
}

func checkNames(id string, job map[string]any) ([]string, error) {
	name := id
	if n, has := job["name"]; has {
		s, ok := n.(string)
		if !ok {
			return nil, fmt.Errorf("its name isn't text")
		}
		name = s
	}
	matrix, err := jobMatrix(job)
	if err != nil {
		return nil, err
	}
	refs := matrixRef.FindAllStringSubmatch(name, -1)
	if len(matrix) == 0 {
		if anyExpression.MatchString(name) {
			return nil, fmt.Errorf("its name %q holds an expression this check can't work out", name)
		}
		return []string{name}, nil
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf("its matrix isn't named in its name %q, so its check names depend on the matrix's order; name each value, as Build (${{ matrix.os }})", name)
	}
	if anyExpression.MatchString(matrixRef.ReplaceAllString(name, "")) {
		return nil, fmt.Errorf("its name %q holds an expression this check can't work out", name)
	}
	used := map[string]bool{}
	for _, ref := range refs {
		if _, ok := matrix[ref[1]]; !ok {
			return nil, fmt.Errorf("its name names matrix.%s, which its matrix doesn't have", ref[1])
		}
		used[ref[1]] = true
	}
	for key := range matrix {
		if !used[key] {
			return nil, fmt.Errorf("its name doesn't name matrix.%s, so two of its entries could report the same check", key)
		}
	}
	combos := []map[string]string{{}}
	for _, key := range sortedKeys(matrix) {
		var next []map[string]string
		for _, c := range combos {
			for _, v := range matrix[key] {
				n := maps.Clone(c)
				n[key] = v
				next = append(next, n)
			}
		}
		combos = next
	}
	out := make([]string, 0, len(combos))
	for _, c := range combos {
		out = append(out, matrixRef.ReplaceAllStringFunc(name, func(ref string) string {
			return c[matrixRef.FindStringSubmatch(ref)[1]]
		}))
	}
	return out, nil
}

func jobMatrix(job map[string]any) (map[string][]string, error) {
	strategy, has := job["strategy"]
	if !has {
		return nil, nil
	}
	s, ok := strategy.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("its strategy isn't a mapping")
	}
	raw, has := s["matrix"]
	if !has {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("its matrix isn't a mapping of lists, so this check can't work out its check names")
	}
	out := map[string][]string{}
	for key, values := range m {
		list, ok := values.([]any)
		if !ok {
			return nil, fmt.Errorf("its matrix's %s isn't a list of values (include, exclude and expressions aren't read), so this check can't work out its check names", key)
		}
		for _, v := range list {
			switch v.(type) {
			case string, int, bool, float64:
				out[key] = append(out[key], fmt.Sprint(v))
			default:
				return nil, fmt.Errorf("its matrix's %s holds a value that isn't text, a number or true or false", key)
			}
		}
	}
	return out, nil
}

func requiredChecks(r *report) (map[string]bool, error) {
	data, err := os.ReadFile(rulesetPath)
	if err != nil {
		return nil, err
	}
	var ruleset struct {
		Rules []struct {
			Type       string `json:"type"`
			Parameters struct {
				Checks []struct {
					Context       string `json:"context"`
					IntegrationID *int   `json:"integration_id"`
				} `json:"required_status_checks"`
			} `json:"parameters"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(data, &ruleset); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	found := false
	for _, rule := range ruleset.Rules {
		if rule.Type != "required_status_checks" {
			continue
		}
		found = true
		for _, c := range rule.Parameters.Checks {
			if out[c.Context] {
				r.add("%s requires %q twice", rulesetPath, c.Context)
			}
			out[c.Context] = true
			if c.IntegrationID == nil || *c.IntegrationID != actionsApp {
				r.add("%s requires %q from an app other than GitHub Actions, whose integration_id is %d and which runs every job here, so another app could pass it", rulesetPath, c.Context, actionsApp)
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("it has no required_status_checks rule")
	}
	return out, nil
}

func texts(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
