package model

import (
	"fmt"
	"slices"
)

const (
	officialHTTP = "http"
	burstOp      = "burst"
	copiesArg    = "copies"
)

type Named struct {
	Copy, Name string
}

func (n Named) In(where string) string {
	if n.Copy == "" {
		return where
	}
	return where + ": " + n.Copy
}

func (c *Config) BurstCopies(st *Step) []map[string]any {
	if c == nil || st == nil {
		return nil
	}
	driver, op, ok := SplitDo(st.Do)
	if !ok || op != burstOp {
		return nil
	}
	if d := c.Drivers[driver]; d.Repository() || d.Official != officialHTTP {
		return nil
	}
	with, _ := st.With.(map[string]any)
	list, _ := with[copiesArg].([]any)
	out := make([]map[string]any, len(list))
	for i, e := range list {
		out[i], _ = e.(map[string]any)
	}
	return out
}

func CopyName(i int) string { return fmt.Sprintf("with.%s[%d]", copiesArg, i) }

func (c *Config) named(st *Step, own, key string) []Named {
	var out []Named
	if own != "" {
		out = append(out, Named{Name: own})
	}
	for i, cp := range c.BurstCopies(st) {
		if name, _ := cp[key].(string); name != "" {
			out = append(out, Named{Copy: CopyName(i), Name: name})
		}
	}
	return out
}

func (c *Config) IdentitiesOf(st *Step) []Named { return c.named(st, st.Identity, "identity") }

func (c *Config) HandlesOf(st *Step) []Named { return c.named(st, st.On, "on") }

func (c *Config) SendsDifferentRequests(st *Step) bool {
	return slices.ContainsFunc(c.BurstCopies(st), func(copied map[string]any) bool {
		return slices.ContainsFunc([]string{"method", "path", "query", "body", "body_text"}, func(key string) bool {
			_, own := copied[key]
			return own
		})
	})
}
