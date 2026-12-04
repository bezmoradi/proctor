package integrity

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/model"
)

const (
	envRule       = "ENV-01"
	envScopeRule  = "ENV-03"
	envManifest   = "ENV-04"
	sampleInstDir = "/proctor-instance-dir"
)

var (
	groupPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	instanceNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
)

func (r *Report) EnvironmentScripts() (prepare, up, down string) {
	if r.Config == nil || r.Config.Environment == nil {
		return "", "", ""
	}
	e := r.Config.Environment
	join := func(s string) string {
		if s == "" {
			return ""
		}
		return r.ProtectedRoot + "/" + s
	}
	return join(e.Prepare), join(e.Up), join(e.Down)
}

func (r *Report) validateEnvironment(c *model.Config) {
	e := c.Environment
	p := r.ConfigPath
	if e == nil {
		return
	}
	for _, f := range []struct{ key, value string }{{"up", e.Up}, {"down", e.Down}, {"prepare", e.Prepare}} {
		switch {
		case f.value == "" && f.key != "prepare":
			r.add(Invalid, envRule, p, "environment.%s is required: the script, relative to %s/, that %s each instance of the environment", f.key, r.ProtectedRoot, map[string]string{"up": "starts", "down": "stops"}[f.key])
		case f.value == "":
		case checkRelPath(f.value) != nil:
			r.add(Invalid, envRule, p, "environment.%s: %v; give a path relative to %s/", f.key, checkRelPath(f.value), r.ProtectedRoot)
		}
	}
	if e.Name != "" && (!instanceNamePattern.MatchString(e.Name) || strings.Contains(e.Name, "--")) {
		r.add(Invalid, envRule, p, "environment.name %q must be 1 to 40 lower-case letters, digits and single dashes, starting and ending with a letter or digit, since instance names (<name>-<number>) become Compose projects, container names and folder names", e.Name)
	}
	tmpl := e.BindingTemplate()
	sample := model.Instance{Index: 1, Name: "proctor-1", Dir: sampleInstDir}
	got := sample.Text(tmpl)
	onlyInstance, hasInstance := model.TemplateRefs(tmpl)
	switch {
	case !onlyInstance:
		r.add(Invalid, envRule, p, "environment.binding %q may hold only ${instance.dir}, ${instance.index} and ${instance.name}", tmpl)
	case !filepath.IsAbs(got):
		r.add(Invalid, envRule, p, "environment.binding %q must be an absolute path, such as %s, so it lies outside the repository", tmpl, model.DefaultInstanceBinding)
	case filepath.Clean(got) != got:
		r.add(Invalid, envRule, p, "environment.binding %q is not in clean form; write it with no . or .. segments and no doubled or trailing /", tmpl)
	case !hasInstance:
		r.add(Invalid, envRule, p, "environment.binding %q holds no ${instance.dir}, ${instance.index} or ${instance.name}, so every instance would write the same file; add one of them, such as %s", tmpl, model.DefaultInstanceBinding)
	}
	if e.Instances != nil && (e.Instances.Max < 1 || e.Instances.Max > model.MaxInstances) {
		r.add(Invalid, envRule, p, "environment.instances.max must be from 1 to %d, got %d", model.MaxInstances, e.Instances.Max)
	}
	if e.ParallelSafe {
		r.checkInstanceScopes(c)
	}
}

func (r *Report) checkInstanceScopes(c *model.Config) {
	for _, name := range sortedKeys(c.Drivers) {
		d := c.Drivers[name]
		if d.Official != "docker" || d.Repository() {
			continue
		}
		pol, err := c.PolicyOf(name)
		if err != nil {
			continue
		}
		obj, _ := pol.(map[string]any)
		entries, _ := obj["scope"].([]any)
		for i, raw := range entries {
			entry, _ := raw.(map[string]any)
			value, _ := entry["value"].(string)
			if !model.HasInstanceRef(value) {
				r.add(Invalid, envScopeRule, r.ConfigPath, "driver %s: scope[%d] value %q holds no ${instance.name} or ${instance.index}, but environment.parallel_safe lets instances share the Docker daemon; each instance would read the others' objects, or none of its own, and an absence check would pass without looking; put ${instance.name} or ${instance.index} in it", name, i, value)
			}
		}
	}
}

func onlyInstanceValues(value string) bool {
	names, err := refs.Names(value)
	for _, n := range names {
		if n != model.InstanceNameRef && n != model.InstanceIndexRef {
			return false
		}
	}
	return err == nil
}

type scopeEntry struct{ label, value string }

func (r *Report) dockerScopes(c *model.Config) map[string][]scopeEntry {
	out := map[string][]scopeEntry{}
	for _, name := range sortedKeys(c.Drivers) {
		d := c.Drivers[name]
		if d.Official != "docker" || d.Repository() {
			continue
		}
		pol, err := c.PolicyOf(name)
		if err != nil {
			continue
		}
		obj, _ := pol.(map[string]any)
		entries, _ := obj["scope"].([]any)
		for _, raw := range entries {
			entry, _ := raw.(map[string]any)
			label, _ := entry["label"].(string)
			value, _ := entry["value"].(string)
			out[name] = append(out[name], scopeEntry{label: label, value: value})
		}
	}
	return out
}

func (r *Report) checkScopeFilters(c *model.Config) {
	if c == nil {
		return
	}
	scopes := r.dockerScopes(c)
	if len(scopes) == 0 {
		return
	}
	samples := []model.Instance{model.NewInstance(c.InstancePrefix(), 1), model.NewInstance(c.InstancePrefix(), 2)}
	reported := map[string]bool{}
	check := func(p, where string, st model.Step) {
		driver, _, ok := model.SplitDo(st.Do)
		scope := scopes[driver]
		if !ok || len(scope) == 0 {
			return
		}
		with, _ := st.With.(map[string]any)
		labels, _ := with["labels"].(map[string]any)
		for _, key := range sortedKeys(labels) {
			value, isText := labels[key].(string)
			if !isText || !onlyInstanceValues(value) {
				continue
			}
			if !neverMatches(scope, key, value, samples) {
				continue
			}
			msg := fmt.Sprintf("%s: labels %s=%q can never match: every entry of driver %s's scope filters label %s on another value, so the step reads nothing and an absence check passes without looking; use the scope's own value, such as %q", where, key, value, driver, key, scope[0].value)
			if !reported[p+"\x00"+msg] {
				reported[p+"\x00"+msg] = true
				r.add(Invalid, envScopeRule, p, "%s", msg)
			}
		}
	}
	for i, inv := range c.Invariants {
		check(r.ConfigPath, fmt.Sprintf("invariants[%d] (%s)", i, inv.ID), inv)
	}
	for i, st := range c.Fixtures.List() {
		check(r.ConfigPath, fmt.Sprintf("fixtures.steps[%d] (%s)", i, st.ID), st)
	}
	for _, sf := range r.Specs {
		for _, sc := range sf.Spec.Scenarios {
			for k, part := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
				for _, st := range part {
					check(sf.Path, stepIn(scenarioWhere(&sc), st.ID, k == 1 && rowStep(&sc)), st)
				}
			}
		}
	}
}

func neverMatches(scope []scopeEntry, key, value string, samples []model.Instance) bool {
	for _, e := range scope {
		if e.label != key {
			return false
		}
	}
	for _, in := range samples {
		for _, e := range scope {
			if in.Text(e.value) == in.Text(value) {
				return false
			}
		}
	}
	return true
}

func (r *Report) loadEnvironment(src Source, c *model.Config) {
	e := c.Environment
	if e == nil {
		return
	}
	for _, s := range []string{e.Prepare, e.Up, e.Down} {
		if s == "" || checkRelPath(s) != nil {
			continue
		}
		full := r.ProtectedRoot + "/" + s
		data, ok, err := src.ReadFile(full)
		switch {
		case err != nil:
			r.add(Invalid, envRule, full, "cannot read the environment script: %v; check its permissions, so the user who runs Proctor can read it", err)
		case !ok:
			r.add(Invalid, envRule, full, "the environment script named in %s isn't there; add it, or fix its path under environment", r.ConfigPath)
		default:
			r.Hashes[full] = sha(data)
			r.checkRunnable(src, full, data)
		}
	}
}

type modeSource interface {
	notExecutable(p string) (fix string, notExec bool)
}

func (r *Report) checkRunnable(src Source, full string, data []byte) {
	if ms, ok := src.(modeSource); ok {
		if fix, notExec := ms.notExecutable(full); notExec {
			r.add(Invalid, envRule, full, "the environment script isn't executable, so run couldn't start it (permission denied); Proctor runs it as a program, not through a shell: %s", fix)
			return
		}
	}
	if !bytes.HasPrefix(data, []byte("#!")) && !executableBinary(data) {
		r.add(Invalid, envRule, full, "the environment script has no #! line, so the system can't run it as a program (exec format error); make its first line name its interpreter, such as #!/bin/sh or #!/usr/bin/env bash")
	}
}

func executableBinary(data []byte) bool {
	for _, magic := range [][]byte{{0x7f, 'E', 'L', 'F'}, {0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf}, {0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe}} {
		if bytes.HasPrefix(data, magic) {
			return true
		}
	}
	return false
}

func (r *Report) validatePlacement(man *model.Manifest, manifestPath string) {
	last := map[string]int{}
	phase := 0
	for i, e := range man.Specifications {
		where := fmt.Sprintf("specifications[%d] (%s)", i, e.ID)
		switch e.Place {
		case "":
			if phase == 2 {
				r.add(Invalid, envManifest, manifestPath, "%s: comes after a file with place: %s; list every_instance_last files at the end of the manifest, so one instance runs files in manifest order", where, model.PlaceLast)
				phase = 3
			}
			if phase == 0 {
				phase = 1
			}
		case model.PlaceFirst:
			if phase != 0 {
				r.add(Invalid, envManifest, manifestPath, "%s: place: %s must come before every other file in the manifest, so one instance runs files in manifest order", where, model.PlaceFirst)
			}
		case model.PlaceLast:
			phase = max(phase, 2)
		default:
			r.add(Invalid, envManifest, manifestPath, "%s: place %q isn't %s or %s; use one of them", where, e.Place, model.PlaceFirst, model.PlaceLast)
		}
		switch {
		case e.Split == "":
		case e.Split != model.SplitScenarios:
			r.add(Invalid, envManifest, manifestPath, "%s: split %q isn't %s, its one value, which lets the file's scenarios run on different instances, each table whole with the tables that share its setup", where, e.Split, model.SplitScenarios)
		case e.Place != "":
			r.add(Invalid, envManifest, manifestPath, "%s: has both split and place; a placed file runs whole on every instance, so it can't be split among them: remove one", where)
		case e.Group != "":
			r.add(Invalid, envManifest, manifestPath, "%s: has both split and group; a group's files run together on one instance, in manifest order, so a file in a group can't be split among instances: remove one", where)
		}
		if e.Group == "" {
			continue
		}
		switch {
		case !groupPattern.MatchString(e.Group):
			r.add(Invalid, envManifest, manifestPath, "%s: group %q must match %s", where, e.Group, groupPattern.String())
		case e.Place != "":
			r.add(Invalid, envManifest, manifestPath, "%s: has both group and place; a placed file runs on every instance, so it belongs to no group: remove one", where)
		}
		if j, seen := last[e.Group]; seen && j != i-1 {
			r.add(Invalid, envManifest, manifestPath, "%s: group %q is split: its files must be listed one after another, so an instance runs them in the order one run does", where, e.Group)
		}
		last[e.Group] = i
	}
}
