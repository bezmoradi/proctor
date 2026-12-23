package model

import (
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

type EnvRef struct {
	Key  string
	Name string
}

func DriverEnvRef(driver, key, name string) EnvRef {
	return EnvRef{Key: "drivers." + driver + "." + key, Name: name}
}

func TokenEnvRef(identity, name string) EnvRef {
	return EnvRef{Key: "identities." + identity + ".token_env", Name: name}
}

func VariantTokenEnvRef(identity, variant, name string) EnvRef {
	return EnvRef{Key: "identities." + identity + ".variants." + variant + ".token_env", Name: name}
}

func VariantHeaderEnvRef(identity, variant, name string) EnvRef {
	return EnvRef{Key: "identities." + identity + ".variants." + variant + ".header_env", Name: name}
}

func SecretEnvRef(secret, name string) EnvRef {
	return EnvRef{Key: "secrets." + secret + ".env", Name: name}
}

func (b *Binding) EnvRefs() []EnvRef {
	var refs []EnvRef
	add := func(ref EnvRef) {
		if ref.Name != "" {
			refs = append(refs, ref)
		}
	}
	for driver, conn := range b.Drivers {
		for key, v := range conn {
			if name, ok := v.(string); ok && strings.HasSuffix(key, "_env") {
				add(DriverEnvRef(driver, key, name))
			}
		}
	}
	for identity, id := range b.Identities {
		add(TokenEnvRef(identity, id.TokenEnv))
		for variant, v := range id.Variants {
			add(VariantTokenEnvRef(identity, variant, v.TokenEnv))
			add(VariantHeaderEnvRef(identity, variant, v.HeaderEnv))
		}
	}
	for secret, s := range b.Secrets {
		add(SecretEnvRef(secret, s.Env))
	}
	slices.SortFunc(refs, func(x, y EnvRef) int { return strings.Compare(x.Key, y.Key) })
	return refs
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
