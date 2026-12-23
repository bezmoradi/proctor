package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
	onDemandType    = "labeled"
)

var (
	prEvents    = []string{"pull_request", "pull_request_target"}
	neededTypes = []string{"opened", "synchronize", "reopened"}
)

type report struct {
	problems []string
}

func (r *report) add(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

type job struct {
	where string
	asked bool
}

func main() {
	var r report
	reported := map[string][]job{}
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
	always := 0
	for _, name := range slices.Sorted(maps.Keys(reported)) {
		jobs := reported[name]
		where := make([]string, len(jobs))
		asked := true
		for i, j := range jobs {
			where[i] = j.where
			asked = asked && j.asked
		}
		if len(jobs) > 1 {
			r.add("%q is reported by %d jobs (%s), so either one could pass the required check for both; give each job its own name", name, len(jobs), strings.Join(where, ", "))
		}
		switch {
		case asked && required[name]:
			r.add("%s requires %q, which only a label starts (%s), so every pull request without the label would wait for it; remove it", rulesetPath, name, where[0])
		case !asked:
			always++
			if !required[name] {
				r.add("%s reports %q on pull requests, which isn't a required check in %s, so the pull request can merge while it fails; add {\"context\": %q, \"integration_id\": %d}", where[0], name, rulesetPath, name, actionsApp)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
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
		fmt.Printf("checkrequired: %d %s: every job that runs on a pull request into %s, but one only a label starts, must be a required check, and must run on every one\n", len(r.problems), what, defaultBranch)
		os.Exit(1)
	}
	fmt.Printf("Required checks: the %d jobs that run on pull requests without being asked for with a label are each a required check in %s, and run on every pull request into %s.\n", always, rulesetPath, defaultBranch)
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

func readWorkflow(file string, reported map[string][]job, r *report) error {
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
	asked := onDemand(triggers)
	if !asked {
		for _, event := range slices.Sorted(maps.Keys(triggers)) {
			checkFilters(file, event, triggers[event], r)
		}
	}
	jobs, ok := doc["jobs"].(map[string]any)
	if !ok {
		return fmt.Errorf("jobs isn't a mapping")
	}
	for _, id := range slices.Sorted(maps.Keys(jobs)) {
		spec, ok := jobs[id].(map[string]any)
		if !ok {
			return fmt.Errorf("job %s isn't a mapping", id)
		}
		where := file + ": job " + id
		if cond, has := spec["if"]; has && !asked && !isAlways(cond) {
			r.add("%s runs only if %v; GitHub counts a skipped required check as passed, so a job that runs on pull requests may have no if but %s", where, cond, alwaysCondition)
		}
		if _, has := spec["uses"]; has {
			r.add("%s calls a reusable workflow, whose check names this check can't work out; run its steps in the job itself", where)
			continue
		}
		name, err := checkName(id, spec)
		if err != nil {
			r.add("%s: %v", where, err)
			continue
		}
		reported[name] = append(reported[name], job{where: where, asked: asked})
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

func onDemand(triggers map[string]any) bool {
	for _, filters := range triggers {
		f, ok := filters.(map[string]any)
		if !ok || !slices.Equal(texts(f["types"]), []string{onDemandType}) {
			return false
		}
	}
	return true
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

func checkName(id string, job map[string]any) (string, error) {
	name := id
	if n, has := job["name"]; has {
		s, ok := n.(string)
		if !ok {
			return "", fmt.Errorf("its name isn't text")
		}
		name = s
	}
	if _, has := job["strategy"]; has {
		return "", fmt.Errorf("it has a strategy, so this check can't work out its check names; write a job of its own for each check")
	}
	if strings.Contains(name, "${{") {
		return "", fmt.Errorf("its name %q holds an expression this check can't work out", name)
	}
	return name, nil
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
