package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func target(t string) string {
	return "topic/" + t
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve}}
	var argsSchema map[string]any
	switch p.Op {
	case OpProduce:
		argsSchema = ProduceArgsSchema
		v.r.Kind = protocol.KindAct
	case OpSubscribe:
		argsSchema = SubscribeArgsSchema
	case OpMessages:
		argsSchema = MessagesArgsSchema
	case OpGroup:
		argsSchema = GroupArgsSchema
	default:
		v.add("EXE-01", "$.do", "unknown operation %q; the kafka driver has %q, %q, %q and %q", p.Op, OpGroup, OpMessages, OpProduce, OpSubscribe)
		return v.r, nil
	}
	if p.Setup && p.Op != OpProduce {
		v.add("FIX-03", "$.do", "reading Kafka is a verification step; setup goes through the application, or produces with kafka.produce")
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refuseFill(v.add, "$.with", p.Args, "a Kafka step")
	if len(schema.Check(argsSchema, p.Args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	if p.Op != OpProduce && matchers(p.Expect) == 0 {
		v.add("EXE-03", "$.expect", "a Kafka read needs at least one expectation")
	}
	m, _ := p.Args.(map[string]any)
	switch p.Op {
	case OpProduce:
		d.validateProduce(v, m)
	case OpSubscribe:
		d.validateSubscribe(v, m)
	case OpGroup:
		d.validateGroup(v, m)
	default:
		validateMessages(v, m)
	}
	return v.r, nil
}

func (v *validation) topic(at, t string) bool {
	if refs.Has(t) {
		v.add(ruleArgs, at, "a topic is named as plain text, not through ${...}, so the policy can be checked before the run: %q", t)
		return false
	}
	if why := topicProblem(t); why != "" {
		v.add(ruleArgs, at, "topic %q %s", t, why)
		return false
	}
	return true
}

func (d *Driver) validateProduce(v *validation, m map[string]any) {
	t, _ := m["topic"].(string)
	if v.topic("$.with.topic", t) {
		v.r.Targets = []string{target(t)}
		v.r.ExactTargets = []string{target(t)}
		if has(d.produces, t) {
			v.r.Uses = []string{produceEntry(t)}
		} else {
			v.add(rulePolicy, "$.with.topic", "topic %q isn't in the policy's %s (%s); produce to one of them, or add it to %s in the kafka driver's policy in proctor.yaml", t, produceKey, listText(d.produces), produceKey)
		}
	}
	key, hasKey := m["key"].(string)
	if hasKey && key == "" {
		v.add(ruleArgs, "$.with.key", "key is empty; leave key out to send a message without one")
	}
	headers := map[string]string{}
	if raw, ok := m["headers"].(map[string]any); ok {
		for k, x := range raw {
			if refs.Has(k) {
				v.add(ruleArgs, "$.with.headers", "a header name is written as plain text, not through ${...}: %q", k)
			}
			s, _ := x.(string)
			headers[k] = s
		}
	}
	if why := headerProblem(headers); why != "" {
		v.add(ruleArgs, "$.with.headers", "%s", why)
	}
	raw, present := m["value"]
	if !present {
		return
	}
	if raw == nil {
		v.add(ruleArgs, "$.with.value", "value is null; give text or JSON, since a null value is a tombstone that deletes the key from a compacted topic, which the driver never sends")
		return
	}
	if len(refs.NamesIn(m)) > 0 {
		return
	}
	value, _, err := encodeValue(raw)
	if err != nil {
		v.add(ruleArgs, "$.with.value", "%v", err)
		return
	}
	var kp *string
	if hasKey {
		kp = &key
	}
	if n := recordSize(kp, value, headers); n > MaxRecord {
		v.add(ruleArgs, "$.with", "the message's key, value and headers hold %d bytes, over the %d bytes the driver sends in one message", n, MaxRecord)
	}
}

func (d *Driver) validateSubscribe(v *validation, m map[string]any) {
	no := false
	v.r.StateCheck = &no
	list, _ := m["topics"].([]any)
	switch {
	case len(list) == 0:
		v.add(ruleArgs, "$.with.topics", "list the topics to read, 1 to %d of the policy's %s", MaxTopics, readTopicsKey)
		return
	case len(list) > MaxTopics:
		v.add(ruleArgs, "$.with.topics", "topics holds %d entries; one subscription takes at most %d", len(list), MaxTopics)
		return
	}
	seen := map[string]int{}
	for i, raw := range list {
		t, isText := raw.(string)
		if !isText {
			continue
		}
		at := fmt.Sprintf("$.with.topics[%d]", i)
		if j, dup := seen[t]; dup {
			v.add(ruleArgs, at, "repeats topics[%d] (%s)", j, t)
			continue
		}
		seen[t] = i
		if !v.topic(at, t) {
			continue
		}
		v.r.Targets = append(v.r.Targets, target(t))
		v.r.ExactTargets = append(v.r.ExactTargets, target(t))
		if !has(d.reads, t) {
			v.add(rulePolicy, at, "topic %q isn't in the policy's %s (%s); subscribe to one of them, or add it to %s in the kafka driver's policy in proctor.yaml", t, readTopicsKey, listText(d.reads), readTopicsKey)
			continue
		}
		v.r.Uses = append(v.r.Uses, readEntry(t))
	}
	d.validateFrom(v, m)
}

func (d *Driver) validateFrom(v *validation, m map[string]any) {
	f, ok := m["from"].(map[string]any)
	if !ok {
		return
	}
	switch x := f["timestamp"].(type) {
	case string:
		if refs.Has(x) {
			return
		}
		if _, err := fromTime(x); err != nil {
			v.add(ruleArgs, "$.with.from.timestamp", "%v", err)
		}
	case json.Number:
		if _, err := fromTime(x); err != nil {
			v.add(ruleArgs, "$.with.from.timestamp", "%v", err)
		}
	case float64:
		if x < 0 || x != float64(int64(x)) {
			v.add(ruleArgs, "$.with.from.timestamp", "from.timestamp %v isn't a whole number of milliseconds since 1970", x)
		}
	}
}

func (d *Driver) validateGroup(v *validation, m map[string]any) {
	g, _ := m["group"].(string)
	known := false
	switch {
	case refs.Has(g):
		v.add(ruleArgs, "$.with.group", "a consumer group is named as plain text, not through ${...}, so the policy can be checked before the run: %q", g)
	case groupProblem(g) != "":
		v.add(ruleArgs, "$.with.group", "consumer group %q %s", g, groupProblem(g))
	default:
		v.r.Targets = []string{"group/" + g}
		v.r.ExactTargets = []string{"group/" + g}
		if has(d.groups, g) {
			known = true
			v.r.Uses = append(v.r.Uses, groupEntry(g))
		} else {
			v.add(rulePolicy, "$.with.group", "consumer group %q isn't in the policy's %s (%s); read one of them, or add it to %s in the kafka driver's policy in proctor.yaml", g, groupsKey, listText(d.groups), groupsKey)
		}
	}
	list, _ := m["topics"].([]any)
	switch {
	case len(list) == 0:
		v.add(ruleArgs, "$.with.topics", "list the topics whose offsets to read, 1 to %d of the policy's %s and %s", MaxTopics, readTopicsKey, produceKey)
		return
	case len(list) > MaxTopics:
		v.add(ruleArgs, "$.with.topics", "topics holds %d entries; one read takes at most %d", len(list), MaxTopics)
		return
	}
	seen := map[string]int{}
	for i, raw := range list {
		t, isText := raw.(string)
		if !isText {
			continue
		}
		at := fmt.Sprintf("$.with.topics[%d]", i)
		if j, dup := seen[t]; dup {
			v.add(ruleArgs, at, "repeats topics[%d] (%s)", j, t)
			continue
		}
		seen[t] = i
		if !v.topic(at, t) {
			continue
		}
		if known {
			if v.r.ShowsEntries == nil {
				v.r.ShowsEntries = map[string]string{}
			}
			v.r.Shows = append(v.r.Shows, target(t))
			v.r.ShowsEntries[target(t)] = groupEntry(g)
		}
		switch {
		case has(d.reads, t):
			v.r.Uses = append(v.r.Uses, readEntry(t))
		case has(d.produces, t):
		default:
			v.add(rulePolicy, at, "topic %q is in neither %s (%s) nor %s (%s) of the policy; read the offsets of a policy topic, or add it to the kafka driver's policy in proctor.yaml", t, readTopicsKey, listText(d.reads), produceKey, listText(d.produces))
		}
	}
}

func validateMessages(v *validation, m map[string]any) {
	for _, name := range []string{"text_contains", "key"} {
		if s, isText := m[name].(string); isText && s == "" {
			v.add(ruleArgs, "$.with."+name, "must not be empty; leave %s out to read every message", name)
		}
	}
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

const fillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

var fillRE = regexp.MustCompile(`^fill\([0-9]+\)$`)

func refuseFill(add func(rule, path, format string, args ...any), at string, value any, place string) {
	switch x := value.(type) {
	case string:
		for _, n := range refs.NamesIn(x) {
			if fillRE.MatchString(n) {
				add("HTTP-02", at, fillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			refuseFill(add, jsonpath.Child(at, k), k, place)
			refuseFill(add, jsonpath.Child(at, k), x[k], place)
		}
	case []any:
		for i, e := range x {
			refuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place)
		}
	}
}
