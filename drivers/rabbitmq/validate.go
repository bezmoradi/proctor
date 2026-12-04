package rabbitmq

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const fillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

var (
	savedRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	valueRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*$`)
	fillRE   = regexp.MustCompile(`^fill\(`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

const errDefaultBind = "the default exchange takes no bindings: RabbitMQ binds every queue to it by the queue's own name only, so a message published there reaches only the queue its routing key names, and a queue of the driver's can't receive a copy. To watch what an application publishes to the default exchange, turn on RabbitMQ's firehose in the environment (rabbitmqctl trace_on -p <vhost>) and subscribe to exchange amq.rabbitmq.trace with routing_key \"publish.\", which receives a copy of every message published to the default exchange with the queue it names in its routing_keys header, or check the effect the message has, such as a row in the application's database"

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
	case OpPublish:
		argsSchema = PublishArgsSchema
		v.r.Kind = protocol.KindAct
	case OpSubscribe:
		argsSchema = SubscribeArgsSchema
	case OpMessages:
		argsSchema = MessagesArgsSchema
	case OpQueue:
		argsSchema = QueueArgsSchema
	default:
		v.add("EXE-01", "$.do", "unknown operation %q; the rabbitmq driver has %q, %q, %q and %q", p.Op, OpMessages, OpPublish, OpQueue, OpSubscribe)
		return v.r, nil
	}
	if p.Setup && p.Op != OpPublish {
		v.add("FIX-03", "$.do", "reading RabbitMQ is a verification step; setup goes through the application")
	}
	if matchers(p.Expect) == 0 {
		what := "a RabbitMQ check"
		if p.Op == OpPublish {
			what = "a RabbitMQ publish"
		}
		v.add("EXE-03", "$.expect", "%s needs at least one expectation", what)
	}
	v.r.Refs = refs.NamesIn(p.Args)
	if len(schema.Check(argsSchema, p.Args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	m, _ := p.Args.(map[string]any)
	switch p.Op {
	case OpPublish:
		d.validatePublish(v, m)
	case OpSubscribe:
		d.validateSubscribe(v, m)
	case OpMessages:
		validateMessages(v, m)
	case OpQueue:
		d.validateQueue(v, m)
	}
	return v.r, nil
}

func (v *validation) exchange(m map[string]any) (string, bool) {
	ex, _ := m["exchange"].(string)
	switch {
	case refs.Has(ex) || refs.HasEscape(ex):
		v.add(ruleArgs, "$.with.exchange", "exchange must be written as plain text, a name from the rabbitmq driver's policy, not %q", ex)
		return "", false
	case ex == DefaultName:
		v.add(ruleArgs, "$.with.exchange", "%s is the default exchange, which a step names as \"\"", DefaultName)
		return "", false
	case ex == "":
		return "", true
	}
	if why := nameProblem(ex, false); why != "" {
		v.add(ruleArgs, "$.with.exchange", "exchange %q %s", ex, why)
		return "", false
	}
	return ex, true
}

func (d *Driver) validatePublish(v *validation, m map[string]any) {
	ex, okEx := v.exchange(m)
	rk, _ := m["routing_key"].(string)
	if okEx && ex == "" {
		switch {
		case refs.Has(rk) || refs.HasEscape(rk):
			v.add(ruleArgs, "$.with.routing_key", "through the default exchange, routing_key names the queue the message goes to, and must be written as plain text, a queue from the policy's %s, not %q", keyPublishQ, rk)
		case rk == "":
			v.add(ruleArgs, "$.with.routing_key", "through the default exchange, routing_key names the queue the message goes to, and can't be empty; name a queue from the policy's %s", keyPublishQ)
		default:
			v.r.Targets = []string{"queue/" + rk}
			v.r.ExactTargets = []string{"queue/" + rk}
			if !d.pol.has(d.pol.publishQ, rk) {
				v.add(rulePolicy, "$.with.routing_key", "queue %q isn't in the policy's %s (%s); publish to a queue listed there, or add it to the rabbitmq driver's policy in proctor.yaml", rk, keyPublishQ, listText(d.pol.publishQ))
			} else {
				v.r.Uses = append(v.r.Uses, entry(keyPublishQ, rk))
			}
		}
	} else if okEx && v.key("$.with.routing_key", rk) {
		v.r.Targets = []string{"exchange/" + ex + "/" + refs.Template(rk, "{}")}
		v.r.ExactTargets = []string{"exchange/" + ex + "/" + rk}
		if !d.pol.has(d.pol.publishX, ex) {
			v.add(rulePolicy, "$.with.exchange", "exchange %q isn't in the policy's %s (%s); publish to an exchange listed there, or add it to the rabbitmq driver's policy in proctor.yaml", ex, keyPublishX, listText(d.pol.publishX))
		} else {
			v.r.Uses = append(v.r.Uses, entry(keyPublishX, ex))
		}
	}
	_, hasBody := m["body"]
	b64, hasB64 := m["body_base64"]
	switch {
	case hasBody == hasB64:
		v.add(ruleArgs, "$.with", "give exactly one of body, the message's text or JSON, and body_base64, its bytes in standard base64; an empty message is body: \"\"")
	case hasB64:
		if s, isText := b64.(string); isText && !refs.Has(s) && !refs.HasEscape(s) {
			if _, err := base64.StdEncoding.DecodeString(s); err != nil {
				v.add(ruleArgs, "$.with.body_base64", "isn't standard base64 with padding")
			}
		}
	}
	props, _ := m["properties"].(map[string]any)
	if h, ok := props["headers"].(map[string]any); ok {
		for _, k := range sortedKeys(h) {
			switch {
			case k == "" || len(k) > 255:
				v.add(ruleArgs, "$.with.properties.headers", "a header name must be 1 to 255 bytes, not %q", k)
			case strings.ContainsFunc(k, unicode.IsControl):
				v.add(ruleArgs, "$.with.properties.headers", "header name %q holds a control character", k)
			}
		}
	}
}

func (d *Driver) validateSubscribe(v *validation, m map[string]any) {
	no := false
	v.r.StateCheck = &no
	ex, _ := m["exchange"].(string)
	if ex == "" {
		v.add(ruleArgs, "$.with.exchange", "%s", errDefaultBind)
		return
	}
	ex, ok := v.exchange(m)
	if !ok {
		return
	}
	rk, _ := m["routing_key"].(string)
	if !v.key("$.with.routing_key", rk) {
		return
	}
	if !d.pol.has(d.pol.bindX, ex) {
		v.add(rulePolicy, "$.with.exchange", "exchange %q isn't in the policy's %s (%s); subscribe to an exchange listed there, or add it to the rabbitmq driver's policy in proctor.yaml", ex, keyBindX, listText(d.pol.bindX))
	} else {
		v.r.Uses = append(v.r.Uses, entry(keyBindX, ex))
	}
	if wildcard(refs.Template(rk, "{}")) {
		v.r.Targets = []string{"exchange/" + ex}
		v.r.ExactTargets = []string{"exchange/" + ex}
		return
	}
	v.r.Targets = []string{"exchange/" + ex + "/" + refs.Template(rk, "{}")}
	v.r.ExactTargets = []string{"exchange/" + ex + "/" + rk}
	if q, ok := strings.CutPrefix(rk, "deliver."); ok && ex == TraceExchange && !refs.Has(rk) && !refs.HasEscape(rk) && nameProblem(q, true) == "" {
		v.r.Targets = append(v.r.Targets, "queue/"+q)
		v.r.ExactTargets = append(v.r.ExactTargets, "queue/"+q)
	}
}

func (d *Driver) validateQueue(v *validation, m map[string]any) {
	q, _ := m["queue"].(string)
	switch {
	case refs.Has(q) || refs.HasEscape(q):
		v.add(ruleArgs, "$.with.queue", "queue must be written as plain text, a name from the policy's %s, not %q", keyObserveQ, q)
		return
	case nameProblem(q, true) != "":
		v.add(ruleArgs, "$.with.queue", "queue %q %s", q, nameProblem(q, true))
		return
	}
	v.r.Targets = []string{"queue/" + q}
	v.r.ExactTargets = []string{"queue/" + q}
	if !d.pol.has(d.pol.observeQ, q) {
		v.add(rulePolicy, "$.with.queue", "queue %q isn't in the policy's %s (%s); read a queue listed there, or add it to the rabbitmq driver's policy in proctor.yaml", q, keyObserveQ, listText(d.pol.observeQ))
		return
	}
	v.r.Uses = append(v.r.Uses, entry(keyObserveQ, q))
}

func wildcard(key string) bool {
	for _, w := range strings.Split(key, ".") {
		if w == "*" || w == "#" {
			return true
		}
	}
	return false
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
	if s == "" {
		v.add(ruleArgs, "$.with.text_contains", "must not be empty; leave text_contains out to read every message")
		return
	}
	v.key("$.with.text_contains", s)
}

func (v *validation) key(at, s string) bool {
	if strings.ContainsFunc(s, unicode.IsControl) {
		v.add(ruleArgs, at, "can't hold a newline or another control character")
		return false
	}
	toks, err := refs.Scan(s)
	if err != nil {
		v.add(ruleArgs, at, "%v", err)
		return false
	}
	ok := true
	literal := 0
	for _, t := range toks {
		if !t.Ref {
			literal += len(t.Text)
			continue
		}
		name := t.Name
		switch {
		case name == "run.id", savedRE.MatchString(name), valueRE.MatchString(name), refs.Computed(name), secretRE.MatchString(name):
		case fillRE.MatchString(name):
			v.add("HTTP-02", at, fillRefusal, name, "a RabbitMQ step")
			ok = false
		default:
			v.add(ruleArgs, at, "unsupported reference ${%s}: use ${run.id}, ${<identity>.<value>} or a value saved by an earlier step", name)
			ok = false
		}
	}
	if at == "$.with.routing_key" && literal > MaxKey {
		v.add(ruleArgs, at, "is longer than %d bytes, the most RabbitMQ takes", MaxKey)
		ok = false
	}
	return ok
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
