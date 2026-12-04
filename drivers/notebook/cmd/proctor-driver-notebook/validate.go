package main

import (
	"context"
	"fmt"
	"regexp"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	yes := true
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{target}, Problems: []protocol.Problem{}, Refs: []string{}}}
	if p.Op != opReceived {
		v.add("EXE-01", "$.do", "the notebook driver has no operation %q; it has %s", p.Op, opReceived)
		return v.r, nil
	}
	refs.RefuseFill(v.add, "$.with", p.Args, "a notebook step")
	if p.Setup {
		v.add("FIX-03", "$.do", "notebook.received reads what the application sent a fake, so it's a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	args := map[string]any{}
	if p.Args != nil {
		m, isObject := p.Args.(map[string]any)
		if !isObject {
			v.add(policyRule, "$.with", "with must be an object with optional to, to_matches, from, text_contains and after")
			return v.r, nil
		}
		args = m
	}
	_, hasTo := args["to"]
	if s, isText := args["to_matches"].(string); isText {
		switch {
		case hasTo:
			v.add(policyRule, "$.with.to_matches", "give to or to_matches, not both: to keeps the messages whose to is exactly that text, to_matches those whose whole to matches the pattern")
		case refs.Has(s):
			v.add(policyRule, "$.with.to_matches", "to_matches must be written out; a pattern can't hold ${...}")
		default:
			if _, err := regexp.Compile(s); err != nil {
				v.add(policyRule, "$.with.to_matches", "to_matches %q isn't an RE2 pattern: %v", s, err)
			}
		}
	}
	if s, isText := args["to"].(string); isText && s == "" {
		v.add(policyRule, "$.with.to", "to is empty; every message has a to that isn't")
	}
	if s, isText := args["text_contains"].(string); isText && s == "" {
		v.add(policyRule, "$.with.text_contains", "text_contains is empty, so it would keep every message; leave it out, or give the text a message must hold, such as \"${run.id}\"")
	}
	if s, isText := args["after"].(string); isText {
		if name, whole := refs.Whole(s); !whole || name == refs.RunID || refs.Computed(name) {
			v.add(policyRule, "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	v.r.Refs = refs.NamesIn(args)
	return v.r, nil
}
