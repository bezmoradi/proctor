package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
)

type Environment struct {
	Name         string          `yaml:"name" json:"name,omitempty"`
	Up           string          `yaml:"up" json:"up"`
	Down         string          `yaml:"down" json:"down"`
	Prepare      string          `yaml:"prepare" json:"prepare,omitempty"`
	Binding      string          `yaml:"binding" json:"binding,omitempty"`
	Instances    *InstanceLimits `yaml:"instances" json:"instances,omitempty"`
	ParallelSafe bool            `yaml:"parallel_safe" json:"parallel_safe,omitempty"`
}

type InstanceLimits struct {
	Max int `yaml:"max" json:"max"`
}

var DockerClientEnv = []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY", "XDG_RUNTIME_DIR"}

const (
	DefaultInstanceBinding = "${instance.dir}/binding.yaml"
	MaxInstances           = 32
	maxInstanceBase        = 40
)

func (c *Config) InstancePrefix() string {
	if c == nil {
		return ""
	}
	if c.Environment != nil && c.Environment.Name != "" {
		return c.Environment.Name
	}
	return c.Project
}

func (e *Environment) BindingTemplate() string {
	if e == nil || e.Binding == "" {
		return DefaultInstanceBinding
	}
	return e.Binding
}

func (e *Environment) MaxInstances() int {
	if e == nil || e.Instances == nil || e.Instances.Max == 0 {
		return 1
	}
	return e.Instances.Max
}

const (
	PlaceFirst     = "every_instance_first"
	PlaceLast      = "every_instance_last"
	SplitScenarios = "scenarios"
)

type Instance struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Dir   string `json:"-"`
}

const (
	InstanceIndexRef = expr.InstanceIndex
	InstanceNameRef  = expr.InstanceName
	InstanceDirRef   = expr.InstanceDir
)

func InstanceBase(project string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(project) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > maxInstanceBase {
		s = strings.TrimRight(s[:maxInstanceBase], "-")
	}
	if s == "" {
		return "proctor"
	}
	return s
}

func NewInstance(project string, index int) Instance {
	return Instance{Index: index, Name: InstanceBase(project) + "-" + strconv.Itoa(index)}
}

func (in Instance) Values() map[string]string {
	v := map[string]string{InstanceIndexRef: strconv.Itoa(in.Index), InstanceNameRef: in.Name}
	if in.Dir != "" {
		v[InstanceDirRef] = in.Dir
	}
	return v
}

func (in Instance) Text(s string) string {
	return refs.Resolve(s, func(name string) (string, bool) {
		switch name {
		case InstanceIndexRef:
			return strconv.Itoa(in.Index), true
		case InstanceNameRef:
			return in.Name, true
		case InstanceDirRef:
			return in.Dir, in.Dir != ""
		}
		return "", false
	})
}

func TemplateRefs(s string) (onlyInstance, hasInstance bool) {
	names, err := refs.Names(s)
	onlyInstance = err == nil
	for _, n := range names {
		switch n {
		case InstanceIndexRef, InstanceNameRef, InstanceDirRef:
			hasInstance = true
		default:
			onlyInstance = false
		}
	}
	return onlyInstance, hasInstance
}

func (in Instance) Apply(v any) any {
	switch t := v.(type) {
	case string:
		return in.Text(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[in.Text(k)] = in.Apply(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = in.Apply(x)
		}
		return out
	}
	return v
}

func HasInstanceRef(s string) bool {
	names, _ := refs.Names(s)
	return slices.Contains(names, InstanceIndexRef) || slices.Contains(names, InstanceNameRef)
}
