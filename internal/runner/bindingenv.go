package runner

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"proctor/internal/model"
)

const (
	longestNameWord      = 15
	longestDigitNameWord = 10
)

var upperCaseName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

type BindingEnv struct {
	Written map[string]string
	Given   []string
}

func (e *BindingEnv) Lookup(name string) (string, bool) {
	if e == nil {
		return "", false
	}
	if v, ok := e.Written[name]; ok {
		return v, true
	}
	return os.LookupEnv(name)
}

func SensitiveValues(vars []string) []string {
	var out []string
	for _, kv := range vars {
		if name, v, ok := strings.Cut(kv, "="); ok && SensitiveName(name) {
			out = append(out, v)
		}
	}
	return out
}

type EnvNames struct {
	env     *BindingEnv
	secrets []string
}

func (e *BindingEnv) Names(b *model.Binding) *EnvNames {
	n := &EnvNames{env: e, secrets: SensitiveValues(os.Environ())}
	if e != nil {
		n.secrets = append(n.secrets, SensitiveValues(e.Given)...)
		for name, v := range e.Written {
			if SensitiveName(name) {
				n.secrets = append(n.secrets, v)
			}
		}
	}
	for _, ref := range b.EnvRefs() {
		if v, ok := e.Lookup(ref.Name); ok {
			n.secrets = append(n.secrets, v)
		}
	}
	return n
}

func (n *EnvNames) Shown(name string) bool {
	for _, v := range n.secrets {
		if slices.ContainsFunc(forms(v), func(form string) bool { return strings.Contains(name, form) }) {
			return false
		}
	}
	_, set := n.env.Lookup(name)
	return set || plausibleName(name)
}

func plausibleName(name string) bool {
	if !upperCaseName.MatchString(name) {
		return false
	}
	for word := range strings.SplitSeq(name, "_") {
		if len(word) > longestNameWord || len(word) > longestDigitNameWord && strings.ContainsAny(word, "0123456789") {
			return false
		}
	}
	return true
}

func (n *EnvNames) notSet(ref model.EnvRef, key string) string {
	if n.Shown(ref.Name) {
		return fmt.Sprintf("environment variable %s is not set", ref.Name)
	}
	return fmt.Sprintf("%s names no environment variable that is set, and its text isn't shown, since it can be a secret's value; give the variable's name there, not its value", key)
}

func (n *EnvNames) variable(ref model.EnvRef) string {
	if n.Shown(ref.Name) {
		return ref.Name
	}
	return "the variable that " + inBinding(ref) + " names"
}

func inBinding(ref model.EnvRef) string {
	return "the binding's " + ref.Key
}
