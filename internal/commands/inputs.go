package commands

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	variableSet    = "set"
	variableEmpty  = "empty"
	variableNotSet = "not_set"

	fromEnvFile = "env_file"
	fromProctor = "proctor"

	githubAPIVar = "GITHUB_API_URL"
)

var (
	variableStates = map[string]bool{variableSet: true, variableEmpty: true, variableNotSet: true}
	timeLimitNames = []string{"ready_timeout", "start_timeout", "up_timeout", "down_timeout", "call_timeout", "max_call", "max_window"}

	authoritativeNames = append(slices.Clone(lifecycle.MinimalNames), githubAPIVar)
)

type runInputs struct {
	TimeLimits         timeLimits        `json:"time_limits"`
	EnvironmentVars    map[string]string `json:"environment_vars"`
	ProctorEnvironment map[string]string `json:"proctor_environment"`
	BindingVariables   []bindingVariable `json:"binding_variables"`
}

type timeLimits struct {
	Ready     string `json:"ready_timeout"`
	Start     string `json:"start_timeout"`
	Up        string `json:"up_timeout,omitempty"`
	Down      string `json:"down_timeout,omitempty"`
	Call      string `json:"call_timeout,omitempty"`
	MaxCall   string `json:"max_call,omitempty"`
	MaxWindow string `json:"max_window,omitempty"`
}

type bindingVariable struct {
	Instance   int    `json:"instance"`
	Name       string `json:"name,omitempty"`
	BindingKey string `json:"binding_key,omitempty"`
	From       string `json:"from"`
	State      string `json:"state"`
}

func newRunInputs(ready, start time.Duration, given, names []string) *runInputs {
	in := &runInputs{TimeLimits: timeLimits{Ready: duration.Format(ready), Start: duration.Format(start)},
		EnvironmentVars: map[string]string{}, ProctorEnvironment: map[string]string{}, BindingVariables: []bindingVariable{}}
	for _, kv := range given {
		name, value, _ := strings.Cut(kv, "=")
		in.EnvironmentVars[name] = variableState(value, true)
	}
	for _, name := range names {
		in.ProctorEnvironment[name] = variableState(os.LookupEnv(name))
	}
	return in
}

func authoritativeInputs(o authOptions) *runInputs {
	names := lifecycle.MinimalNames
	if !o.rehearse {
		names = authoritativeNames
	}
	in := newRunInputs(o.readyTimeout, o.startTimeout, o.envVars, names)
	in.scriptLimits(o.upTimeout, o.downTimeout)
	return in
}

func localInputs(o runOptions, cfg *model.Config) *runInputs {
	names := lifecycle.MinimalNames
	if o.reuse != 0 {
		names = runner.DriverEnvNames
	}
	in := newRunInputs(o.readyTimeout, o.startTimeout, nil, names)
	if o.reuse == 0 {
		in.scriptLimits(o.upTimeout, o.downTimeout)
	}
	in.configured(cfg)
	return in
}

func (in *runInputs) scriptLimits(up, down time.Duration) {
	in.TimeLimits.Up, in.TimeLimits.Down = duration.Format(up), duration.Format(down)
}

func (in *runInputs) configured(cfg *model.Config) {
	maxCall, callErr := cfg.TimeLimits.MaxCallLimit()
	maxWindow, windowErr := cfg.TimeLimits.MaxWindowLimit()
	if callErr != nil || windowErr != nil {
		return
	}
	in.TimeLimits.Call = duration.Format(runner.DefaultCallTimeout(maxCall))
	in.TimeLimits.MaxCall, in.TimeLimits.MaxWindow = duration.Format(maxCall), duration.Format(maxWindow)
}

func variableState(value string, set bool) string {
	switch {
	case !set:
		return variableNotSet
	case value == "":
		return variableEmpty
	}
	return variableSet
}

func bindingVariables(instance int, b *model.Binding, env *runner.BindingEnv) []bindingVariable {
	var out []bindingVariable
	names := env.Names(b)
	for _, ref := range b.EnvRefs() {
		v := bindingVariable{Instance: instance, Name: ref.Name, From: fromEnvFile, State: variableState(env.Lookup(ref.Name))}
		if _, written := env.Written[ref.Name]; !written {
			v.From = fromProctor
		}
		if !names.Shown(ref.Name) {
			v.Name, v.BindingKey = "", ref.Key
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	slices.SortStableFunc(out, func(x, y bindingVariable) int { return strings.Compare(x.Name, y.Name) })
	return out
}
