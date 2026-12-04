package redis

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	secretRefusal = "${%s} can't stand in %s: the redis driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, \"Where a secret may stand\")"
	fillRefusal   = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"
)

var (
	savedRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	valueRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*$`)
	fillRE   = regexp.MustCompile(`^fill\(`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

const errScoped = "redis.keys lists every key that matches, other scenarios' and earlier runs' included; give a match that holds ${run.id}, a ${uuid.<label>} or a value saved by an earlier step, such as session:${run.id}:*"

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve}}
	var argsSchema map[string]any
	switch p.Op {
	case OpKey:
		argsSchema = KeyArgsSchema
	case OpKeys:
		argsSchema = KeysArgsSchema
	case OpSubscribe:
		argsSchema = SubscribeArgsSchema
	case OpMessages:
		argsSchema = MessagesArgsSchema
	default:
		v.add("EXE-01", "$.do", "unknown operation %q; the redis driver has %q, %q, %q and %q", p.Op, OpKey, OpKeys, OpSubscribe, OpMessages)
		return v.r, nil
	}
	if p.Setup {
		v.add("FIX-03", "$.do", "reading Redis is a verification step; setup goes through the application")
	}
	for _, msg := range schema.Check(argsSchema, p.Args, schema.AllowRefs) {
		v.add(ruleArgs, "$.with", "%s", msg)
	}
	if matchers(p.Expect) == 0 {
		v.add("EXE-03", "$.expect", "a Redis check needs at least one expectation")
	}
	m, _ := p.Args.(map[string]any)
	v.r.Refs = refs.NamesIn(p.Args)
	switch p.Op {
	case OpSubscribe:
		d.validateSubscribe(v, m)
		return v.r, nil
	case OpMessages:
		validateMessages(v, m)
		return v.r, nil
	}
	arg := "key"
	if p.Op == OpKeys {
		arg = "match"
	}
	s, isText := m[arg].(string)
	if !isText {
		return v.r, nil
	}
	v.r.Targets = []string{"key/" + refs.Template(s, "{}")}
	at := "$.with." + arg
	g, scoped, ok := v.template(at, s, p.Op == OpKeys)
	if p.Op == OpKeys && !scoped {
		v.add(ruleScope, at, "%s", errScoped)
	}
	if !ok {
		return v.r, nil
	}
	cover := d.covering(g)
	if len(cover) == 0 {
		if p.Op == OpKey {
			v.add(rulePolicy, at, "key %q isn't inside the policy's key patterns (%s), whatever text each ${...} stands for; read a key inside one, or add a pattern that covers it to the redis driver's policy in proctor.yaml", s, d.policyText())
		} else {
			v.add(rulePolicy, at, "match %q can name keys outside the policy's key patterns (%s), with each ${...} standing for any text; every key it can match must lie inside one pattern, so narrow the match or add a pattern that covers it to the redis driver's policy in proctor.yaml", s, d.policyText())
		}
		return v.r, nil
	}
	for _, c := range cover {
		v.r.Uses = append(v.r.Uses, entryKey(c))
	}
	return v.r, nil
}

func (d *Driver) validateSubscribe(v *validation, m map[string]any) {
	no := false
	v.r.StateCheck = &no
	channels, _ := m["channels"].([]any)
	patterns, _ := m["patterns"].([]any)
	total := len(channels) + len(patterns)
	switch {
	case total == 0:
		v.add(ruleArgs, "$.with", "give channels, the channels to subscribe to, patterns, the patterns to subscribe to with PSUBSCRIBE, or both")
		return
	case total > MaxChannels:
		v.add(ruleArgs, "$.with", "channels and patterns hold %d entries together; one subscription takes at most %d", total, MaxChannels)
		return
	}
	uses := map[string]bool{}
	check := func(name string, list []any, isGlob bool) {
		seen := map[string]int{}
		for i, raw := range list {
			s, isText := raw.(string)
			if !isText {
				continue
			}
			at := fmt.Sprintf("$.with.%s[%d]", name, i)
			if j, dup := seen[s]; dup {
				v.add(ruleArgs, at, "repeats %s[%d] (%s)", name, j, s)
				continue
			}
			seen[s] = i
			prefix := "channel/"
			if isGlob {
				prefix = "pattern/"
			}
			v.r.Targets = append(v.r.Targets, prefix+refs.Template(s, "{}"))
			g, _, ok := v.template(at, s, isGlob)
			if !ok {
				continue
			}
			cover := covering(d.channels, g)
			if len(cover) == 0 {
				if isGlob {
					v.add(rulePolicy, at, "pattern %q can match channels outside the policy's channel patterns (%s), with each ${...} standing for any text; every channel it can match must lie inside one pattern, so narrow it or add a pattern that covers it to channels in the redis driver's policy in proctor.yaml", s, d.channelText())
				} else {
					v.add(rulePolicy, at, "channel %q isn't inside the policy's channel patterns (%s), whatever text each ${...} stands for; subscribe to a channel inside one, or add a pattern that covers it to channels in the redis driver's policy in proctor.yaml", s, d.channelText())
				}
				continue
			}
			for _, c := range cover {
				uses[c] = true
			}
		}
	}
	check("channels", channels, false)
	check("patterns", patterns, true)
	for _, c := range sortedKeys(uses) {
		v.r.Uses = append(v.r.Uses, channelEntry(c))
	}
}

func validateMessages(v *validation, m map[string]any) {
	raw, has := m["text_contains"]
	if !has {
		return
	}
	s, isText := raw.(string)
	if !isText {
		return
	}
	at := "$.with.text_contains"
	if s == "" {
		v.add(ruleArgs, at, "must not be empty; leave text_contains out to read every message")
		return
	}
	v.template(at, s, false)
}

func (v *validation) template(at, s string, isGlob bool) (glob, bool, bool) {
	switch {
	case s == "":
		v.add(ruleArgs, at, "must not be empty")
		return nil, false, false
	case strings.ContainsFunc(s, unicode.IsControl):
		v.add(ruleArgs, at, "can't hold a newline or another control character")
		return nil, false, false
	}
	toks, err := refs.Scan(s)
	if err != nil {
		v.add(ruleArgs, at, "%v", err)
		return nil, false, false
	}
	var g glob
	scoped, ok := false, true
	part := func(p string) {
		if !isGlob {
			g = append(g, literal(p)...)
			return
		}
		pg, err := parseGlob(p)
		if err != nil {
			v.add(ruleArgs, at, "match %q: every [ needs its ], and ${...} can't stand inside [...]", s)
			ok = false
			return
		}
		g = append(g, pg...)
	}
	before := ""
	for _, t := range toks {
		if !t.Ref {
			before += t.Text
			continue
		}
		if isGlob && strings.HasSuffix(before, `\`) && (len(before)-len(strings.TrimRight(before, `\`)))%2 == 1 {
			v.add(ruleArgs, at, "match %q: a \\ can't come right before ${...}, since it would escape the inserted value's first character", s)
			ok = false
		}
		part(before)
		before = ""
		name := t.Name
		switch {
		case refs.RunScoped(name), savedRE.MatchString(name):
			scoped = true
		case valueRE.MatchString(name), refs.Computed(name):
		case secretRE.MatchString(name):
			v.add("HTTP-02", at, secretRefusal, name, "a Redis step")
			ok = false
		case fillRE.MatchString(name):
			v.add("HTTP-02", at, fillRefusal, name, "a Redis step")
			ok = false
		default:
			v.add(ruleArgs, at, "unsupported reference ${%s}: use ${run.id}, ${<identity>.<value>} or a value saved by an earlier step", name)
			ok = false
		}
		if len(g) == 0 || g[len(g)-1].kind != tokStar {
			g = append(g, token{kind: tokStar})
		}
	}
	part(before)
	return g, scoped, ok
}

func matchers(expect any) int {
	m, _ := expect.(map[string]any)
	n := 0
	for _, v := range m {
		switch t := v.(type) {
		case map[string]any:
			n += len(t)
		case []any:
			n += len(t)
		}
	}
	return n
}
