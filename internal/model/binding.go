package model

import (
	"maps"
	"slices"
	"strings"
)

type Binding struct {
	Drivers     map[string]map[string]any  `yaml:"drivers"`
	Identities  map[string]BindingIdentity `yaml:"identities"`
	Secrets     map[string]BindingSecret   `yaml:"secrets"`
	Environment string                     `yaml:"environment"`
	Image       *BindingImage              `yaml:"image"`
	Images      map[string]*BindingImage   `yaml:"images"`
	Programs    map[string]*BindingProgram `yaml:"programs"`
	AppLogs     *BindingAppLogs            `yaml:"app_logs"`
}

func (b *Binding) EnvNames() []string {
	names := map[string]bool{}
	for _, conn := range b.Drivers {
		for key, v := range conn {
			if name, ok := v.(string); ok && strings.HasSuffix(key, "_env") {
				names[name] = true
			}
		}
	}
	for _, id := range b.Identities {
		names[id.TokenEnv] = true
		for _, v := range id.Variants {
			names[v.TokenEnv], names[v.HeaderEnv] = true, true
		}
	}
	for _, s := range b.Secrets {
		names[s.Env] = true
	}
	delete(names, "")
	return slices.Sorted(maps.Keys(names))
}

type BindingAppLogs struct {
	File string `yaml:"file"`
	OTel string `yaml:"otel"`
}

type BindingIdentity struct {
	TokenEnv string                    `yaml:"token_env"`
	Values   map[string]string         `yaml:"values"`
	Variants map[string]BindingVariant `yaml:"variants"`
}

type BindingVariant struct {
	TokenEnv  string `yaml:"token_env"`
	HeaderEnv string `yaml:"header_env"`
}

type BindingSecret struct {
	Env string `yaml:"env"`
}

type BindingProgram struct {
	Path        string `yaml:"path" json:"path"`
	BuiltSHA256 string `yaml:"built_sha256" json:"built_sha256"`
}

type BindingImage struct {
	BuiltDigest   string `yaml:"built_digest" json:"built_digest"`
	RunningDigest string `yaml:"running_digest" json:"running_digest,omitempty"`
	RunBy         string `yaml:"-" json:"run_by,omitempty"`
}
