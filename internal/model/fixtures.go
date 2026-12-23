package model

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/expr"
)

const FixturesPhase = "fixtures"

func FixtureRef(i int) StepRef {
	return StepRef{Phase: FixturesPhase, Index: i}
}

type Fixtures struct {
	Steps   []Step   `yaml:"steps"`
	Refresh *Refresh `yaml:"refresh"`
}

type Refresh struct {
	BeforeExpiry string `yaml:"before_expiry" json:"before_expiry,omitempty" strictyaml:"duration"`
}

const (
	DefaultBeforeExpiry = 2 * time.Minute
	MinBeforeExpiry     = time.Second
	MaxBeforeExpiry     = 24 * time.Hour
)

func (f *Fixtures) List() []Step {
	if f == nil {
		return nil
	}
	return f.Steps
}

func (f *Fixtures) Refreshes() bool { return f != nil && f.Refresh != nil }

func (r *Refresh) Margin() (time.Duration, error) {
	if r == nil || r.BeforeExpiry == "" {
		return DefaultBeforeExpiry, nil
	}
	d, err := ParseDuration(r.BeforeExpiry)
	switch {
	case err != nil:
		return 0, fmt.Errorf("fixtures.refresh.before_expiry: %w", err)
	case d < MinBeforeExpiry || d > MaxBeforeExpiry:
		return 0, fmt.Errorf("fixtures.refresh.before_expiry %s must be from %s to %s", duration.Format(d), duration.Format(MinBeforeExpiry), duration.Format(MaxBeforeExpiry))
	}
	return d, nil
}

type FixtureSave struct {
	Step   int
	StepID string
	From   SaveFrom
}

func (c *Config) FixtureSaves() map[string]FixtureSave {
	out := map[string]FixtureSave{}
	if c == nil {
		return out
	}
	for i, st := range c.Fixtures.List() {
		for _, name := range slices.Sorted(maps.Keys(st.Save)) {
			if _, taken := out[name]; !taken {
				out[name] = FixtureSave{Step: i, StepID: st.ID, From: st.Save[name]}
			}
		}
	}
	return out
}

func (c *Config) FixtureCredentials() map[string]CredentialSource {
	out := map[string]CredentialSource{}
	if c == nil {
		return out
	}
	for _, st := range c.Fixtures.List() {
		for _, name := range slices.Sorted(maps.Keys(st.Save)) {
			sv := st.Save[name]
			if _, taken := out[sv.CredentialFor]; sv.CredentialFor != "" && !taken {
				out[sv.CredentialFor] = CredentialSource{Step: st.ID, Save: name, From: sv}
			}
		}
	}
	return out
}

func (c *Config) FixtureFed(identity string) bool {
	_, ok := c.FixtureCredentials()[identity]
	return ok
}

func FixtureVar(name string) string { return expr.FixturePrefix + name }
