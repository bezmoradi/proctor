package rabbitmq

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name          = "rabbitmq"
	OpPublish     = "publish"
	OpSubscribe   = "subscribe"
	OpMessages    = "messages"
	OpQueue       = "queue"
	TraceExchange = "amq.rabbitmq.trace"
	DefaultName   = "amq.default"
	MaxNames      = 64
	MaxName       = 255
	MaxKey        = 255
	MaxOpen       = 16
	MaxMessages   = 10000
	MaxKept       = 12 << 20
	MaxBody       = 8 << 20
	CallTimeout   = 10 * time.Second
	ReadyAttempt  = 3 * time.Second
	ruleArgs      = "RABBITMQ-01"
	rulePolicy    = "RABBITMQ-02"
	ruleBinding   = "RABBITMQ-03"
	ruleProof     = "RABBITMQ-04"
	rulePublish   = "RABBITMQ-05"
	keyPublishX   = "publish_exchanges"
	keyPublishQ   = "publish_queues"
	keyBindX      = "bind_exchanges"
	keyObserveQ   = "observe_queues"
)

var nameRE = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

var (
	text     = map[string]any{"type": "string"}
	flag     = map[string]any{"type": "boolean"}
	count    = map[string]any{"type": "integer", "minimum": 0}
	textList = map[string]any{"type": "array", "items": text}
)

var propertiesArgSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"content_type":     text,
		"content_encoding": text,
		"correlation_id":   text,
		"message_id":       text,
		"reply_to":         text,
		"type":             text,
		"app_id":           text,
		"expiration":       map[string]any{"type": "string", "pattern": `^[0-9]+$`},
		"delivery_mode":    map[string]any{"type": "integer", "enum": []any{1, 2}},
		"priority":         map[string]any{"type": "integer", "minimum": 0, "maximum": 255},
		"headers":          map[string]any{"type": "object"},
	},
	"additionalProperties": false,
}

var PublishArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"exchange":    text,
		"routing_key": text,
		"body":        true,
		"body_base64": text,
		"mandatory":   flag,
		"properties":  propertiesArgSchema,
	},
	"required":             []string{"exchange", "routing_key"},
	"additionalProperties": false,
}

var PublishFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"confirmed":   flag,
		"mandatory":   flag,
		"exchange":    text,
		"routing_key": text,
	},
	"required":             []string{"confirmed", "exchange", "mandatory", "routing_key"},
	"additionalProperties": false,
}

var SubscribeArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"exchange":    text,
		"routing_key": text,
	},
	"required":             []string{"exchange", "routing_key"},
	"additionalProperties": false,
}

var SubscribeFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"subscribed":  flag,
		"exchange":    text,
		"routing_key": text,
	},
	"required":             []string{"exchange", "routing_key", "subscribed"},
	"additionalProperties": false,
}

var MessagesArgsSchema = map[string]any{
	"type":                 []string{"object", "null"},
	"properties":           map[string]any{"text_contains": text},
	"additionalProperties": false,
}

var propertiesFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"content_type":     text,
		"content_encoding": text,
		"correlation_id":   text,
		"message_id":       text,
		"reply_to":         text,
		"type":             text,
		"app_id":           text,
		"user_id":          text,
		"expiration":       text,
		"timestamp":        text,
		"delivery_mode":    count,
		"priority":         count,
		"headers":          map[string]any{"type": "object"},
	},
	"additionalProperties": false,
}

var MessagesFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count": count,
		"messages": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"exchange":    text,
					"routing_key": text,
					"redelivered": flag,
					"text":        text,
					"base64":      text,
					"json":        true,
					"properties":  propertiesFactSchema,
				},
				"required":             []string{"exchange", "properties", "redelivered", "routing_key"},
				"additionalProperties": false,
			},
		},
		"overflow":        flag,
		"overflow_reason": text,
		"closed":          flag,
		"close_reason":    text,
	},
	"required":             []string{"closed", "count", "messages", "overflow"},
	"additionalProperties": false,
}

var QueueArgsSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"queue": text},
	"required":             []string{"queue"},
	"additionalProperties": false,
}

var QueueFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"queue":                   text,
		"type":                    text,
		"state":                   text,
		"consumers":               count,
		"messages":                count,
		"messages_ready":          count,
		"messages_unacknowledged": count,
	},
	"required":             []string{"queue"},
	"additionalProperties": false,
}

var PolicySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		keyPublishX: textList,
		keyPublishQ: textList,
		keyBindX:    textList,
		keyObserveQ: textList,
	},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type":                 []string{"object", "null"},
	"properties":           map[string]any{"ca_bundle": text},
	"additionalProperties": false,
}

type policy struct {
	publishX []string
	publishQ []string
	bindX    []string
	observeQ []string
}

func (p policy) has(list []string, name string) bool {
	for _, n := range list {
		if n == name {
			return true
		}
	}
	return false
}

type Driver struct {
	pol  policy
	conn *binding

	mu    sync.Mutex
	amqp  *amqp.Connection
	next  int
	subs  map[string]*subscription
	pubMu sync.Mutex
}

func New() *Driver {
	return &Driver{subs: map[string]*subscription{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpPublish,
			Kind:       protocol.KindAct,
			ArgsSchema: PublishArgsSchema,
			FactSchema: PublishFactSchema,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.body", "$.properties"},
			SecretArgs: []string{"$.body", "$.properties.headers"},
		}, {
			Name:        OpSubscribe,
			Kind:        protocol.KindObserve,
			ArgsSchema:  SubscribeArgsSchema,
			FactSchema:  SubscribeFactSchema,
			OpensHandle: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:        OpMessages,
			Kind:        protocol.KindObserve,
			ArgsSchema:  MessagesArgsSchema,
			FactSchema:  MessagesFactSchema,
			UsesHandle:  true,
			Accumulates: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:       OpQueue,
			Kind:       protocol.KindObserve,
			ArgsSchema: QueueArgsSchema,
			FactSchema: QueueFactSchema,
			Credential: protocol.CredentialNone,
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	pol, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.pol = pol
	if p.Connection == nil {
		if len(p.Secrets) > 0 {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: a secret was given without a connection (%s)", ruleBinding)
		}
		return nil
	}
	b, err := parseBinding(p.Connection, p.Secrets)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.conn = b
	b.grant = d.grantCommand()
	return nil
}

func parsePolicy(raw any) (policy, error) {
	if msgs := schema.Check(PolicySchema, raw); len(msgs) > 0 {
		return policy{}, fmt.Errorf("policy: %s; the rabbitmq driver's policy is %s: [<exchange>, ...], the exchanges steps may publish to, %s: [<queue>, ...], the queues they may publish to through the default exchange, %s: [<exchange>, ...], the exchanges they may bind a queue to, and %s: [<queue>, ...], the queues rabbitmq.queue may read through the management API (%s)", strings.Join(msgs, "; "), keyPublishX, keyPublishQ, keyBindX, keyObserveQ, rulePolicy)
	}
	var given struct {
		PublishX *[]string `json:"publish_exchanges"`
		PublishQ *[]string `json:"publish_queues"`
		BindX    *[]string `json:"bind_exchanges"`
		ObserveQ *[]string `json:"observe_queues"`
	}
	if err := protocol.Decode(raw, &given); err != nil {
		return policy{}, fmt.Errorf("policy: %v (%s)", err, rulePolicy)
	}
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if given.PublishX == nil && given.PublishQ == nil && given.BindX == nil && given.ObserveQ == nil {
		bad("give %s, the exchanges steps may publish to, %s, the queues they may publish to through the default exchange, %s, the exchanges they may bind a queue to, %s, the queues they may read the depth and consumers of, or more than one", keyPublishX, keyPublishQ, keyBindX, keyObserveQ)
	}
	list := func(key string, in *[]string, queue bool) []string {
		if in == nil {
			return nil
		}
		switch {
		case len(*in) == 0:
			bad("%s is empty; list the names, or leave %s out", key, key)
		case len(*in) > MaxNames:
			bad("%s has %d names; at most %d are allowed", key, len(*in), MaxNames)
		}
		seen := map[string]int{}
		var out []string
		for i, n := range *in {
			at := fmt.Sprintf("%s[%d]", key, i)
			if why := nameProblem(n, queue); why != "" {
				bad("%s: %q %s", at, n, why)
				continue
			}
			if j, dup := seen[n]; dup {
				bad("%s repeats %s[%d] (%s)", at, key, j, n)
				continue
			}
			seen[n] = i
			switch {
			case !queue && n == DefaultName:
				bad("%s: %s is the default exchange, which steps name as \"\"; list the queues a publish may reach through it in %s", at, n, keyPublishQ)
				continue
			case key == keyPublishX && n == TraceExchange:
				bad("%s: %s is RabbitMQ's firehose, an internal exchange no client may publish to; list it in %s to subscribe to it", at, n, keyBindX)
				continue
			}
			out = append(out, n)
		}
		return out
	}
	pol := policy{
		publishX: list(keyPublishX, given.PublishX, false),
		publishQ: list(keyPublishQ, given.PublishQ, true),
		bindX:    list(keyBindX, given.BindX, false),
		observeQ: list(keyObserveQ, given.ObserveQ, true),
	}
	if len(msgs) > 0 {
		return policy{}, fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rulePolicy)
	}
	return pol, nil
}

func nameProblem(n string, queue bool) string {
	what := "an exchange name"
	if queue {
		what = "a queue name"
	}
	switch {
	case n == "":
		return "is empty"
	case len(n) > MaxName:
		return fmt.Sprintf("is longer than %d bytes", MaxName)
	case !nameRE.MatchString(n):
		return fmt.Sprintf("isn't %s the driver takes: use only letters, digits and . _ : -", what)
	case queue && strings.HasPrefix(n, "amq."):
		return "starts with amq., which RabbitMQ keeps for its own queues"
	}
	return ""
}

func entry(key, name string) string {
	return key + ": " + name
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	var out []protocol.PolicyEntry
	for _, n := range d.pol.publishX {
		out = append(out, protocol.PolicyEntry{Key: entry(keyPublishX, n), Rule: rulePolicy, Use: "a rabbitmq.publish to exchange " + n})
	}
	for _, n := range d.pol.publishQ {
		out = append(out, protocol.PolicyEntry{Key: entry(keyPublishQ, n), Rule: rulePolicy, Use: "a rabbitmq.publish through the default exchange to queue " + n})
	}
	for _, n := range d.pol.bindX {
		out = append(out, protocol.PolicyEntry{Key: entry(keyBindX, n), Rule: rulePolicy, Use: "a rabbitmq.subscribe on exchange " + n})
	}
	for _, n := range d.pol.observeQ {
		out = append(out, protocol.PolicyEntry{Key: entry(keyObserveQ, n), Rule: rulePolicy, Use: "a rabbitmq.queue that reads queue " + n})
	}
	return out
}

func listText(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func (d *Driver) reach() string {
	var parts []string
	if len(d.pol.publishX) > 0 {
		parts = append(parts, "publishes to exchanges "+listText(d.pol.publishX))
	}
	if len(d.pol.publishQ) > 0 {
		parts = append(parts, "publishes through the default exchange to queues "+listText(d.pol.publishQ))
	}
	if len(d.pol.bindX) > 0 {
		parts = append(parts, "binds queues of its own, server-named, exclusive and auto-delete, to exchanges "+listText(d.pol.bindX))
	}
	if len(d.pol.observeQ) > 0 {
		parts = append(parts, "reads the depth and consumers of queues "+listText(d.pol.observeQ)+" through the management API")
	}
	return strings.Join(parts, "; ")
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.conn == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the rabbitmq driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyAttempt)
	defer cancel()
	c, err := d.connection(ctx)
	if err != nil {
		e := d.conn.classify(ctx, err, "connecting to "+d.conn.where())
		return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
	}
	var missing []string
	check := func(kind, name string, f func(*amqp.Channel) error) error {
		ch, err := c.Channel()
		if err != nil {
			return err
		}
		defer closeQuietly(ch)
		err = await(ctx, ch, func() error { return f(ch) })
		switch code(err) {
		case 0:
			return nil
		case amqp.NotFound:
			missing = append(missing, kind+" "+name)
			return nil
		}
		return err
	}
	exchanges := map[string]bool{}
	for _, n := range append(append([]string(nil), d.pol.publishX...), d.pol.bindX...) {
		exchanges[n] = true
	}
	for _, n := range sortedKeys(exchanges) {
		if err := check("exchange", n, func(ch *amqp.Channel) error {
			return ch.ExchangeDeclarePassive(n, amqp.ExchangeDirect, false, false, false, false, nil)
		}); err != nil {
			if code(err) == amqp.AccessRefused {
				return protocol.ReadyResult{Lasting: true, Detail: fmt.Sprintf("checking that exchange %s exists on %s: RabbitMQ refused it (%s); RabbitMQ answers so when user %s has no permission on the exchange: grant write permission on the exchanges the policy publishes to and read permission on those it binds to, with %s", n, d.conn.where(), d.conn.scrub(err.Error()), d.conn.user, d.conn.grant)}, nil
			}
			e := d.conn.classify(ctx, err, "checking that exchange "+n+" exists on "+d.conn.where())
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
		}
	}
	if len(missing) > 0 {
		return protocol.ReadyResult{Detail: fmt.Sprintf("%s: %s %s exist yet; the driver waits for the application or the environment to declare %s", d.conn.where(), strings.Join(missing, ", "), plural(len(missing), "doesn't", "don't"), plural(len(missing), "it", "them"))}, nil
	}
	if r, done := d.readyQueues(ctx); done {
		return r, nil
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("connected to %s, where every exchange of the policy exists; the driver %s", d.conn.where(), d.reach())}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	delete(d.subs, p.Handle)
	d.mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CauseInvalidRequest, "the rabbitmq driver has no open subscription %q", p.Handle)
	}
	return s.shut()
}

func (d *Driver) Shutdown() {
	d.mu.Lock()
	all := make([]*subscription, 0, len(d.subs))
	for id, s := range d.subs {
		all = append(all, s)
		delete(d.subs, id)
	}
	c := d.amqp
	d.amqp = nil
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Go(func() { _ = s.shut() })
	}
	wg.Wait()
	if c != nil {
		_ = c.CloseDeadline(time.Now().Add(shutWait))
	}
}

func callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, CallTimeout)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
