package kafka

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name          = "kafka"
	OpProduce     = "produce"
	OpSubscribe   = "subscribe"
	OpMessages    = "messages"
	OpGroup       = "group_offsets"
	MaxTopics     = 16
	MaxPolicy     = 64
	MaxOpen       = 16
	MaxMessages   = 10000
	MaxKept       = 12 << 20
	MaxRecord     = 8 << 20
	MaxHeaders    = 64
	MaxTopicName  = 249
	MaxGroupName  = 255
	CallTimeout   = 10 * time.Second
	ReadyAttempt  = 3 * time.Second
	excerptBytes  = 4096
	ruleArgs      = "KAFKA-01"
	rulePolicy    = "KAFKA-02"
	ruleBinding   = "KAFKA-03"
	readTopicsKey = "read_topics"
	produceKey    = "produce_topics"
	groupsKey     = "read_groups"
	readyKey      = "ready_groups"
)

var (
	text      = map[string]any{"type": "string"}
	flag      = map[string]any{"type": "boolean"}
	count     = map[string]any{"type": "integer", "minimum": 0}
	textList  = map[string]any{"type": "array", "items": text}
	stringMap = map[string]any{"type": "object", "additionalProperties": text}
)

var ProduceArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"topic":   text,
		"key":     text,
		"value":   true,
		"headers": stringMap,
	},
	"required":             []string{"topic", "value"},
	"additionalProperties": false,
}

var ProduceFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"partition": count,
		"offset":    count,
	},
	"required":             []string{"offset", "partition"},
	"additionalProperties": false,
}

var SubscribeArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"topics": textList,
		"from": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"timestamp": map[string]any{"type": []string{"string", "integer"}}},
			"required":             []string{"timestamp"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"topics"},
	"additionalProperties": false,
}

var SubscribeFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"subscribed": flag,
		"topics":     textList,
		"partitions": count,
	},
	"required":             []string{"partitions", "subscribed", "topics"},
	"additionalProperties": false,
}

var MessagesArgsSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"text_contains": text,
		"key":           text,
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
					"topic":          text,
					"partition":      count,
					"offset":         count,
					"timestamp":      text,
					"key":            text,
					"key_base64":     text,
					"headers":        stringMap,
					"headers_base64": stringMap,
					"text":           text,
					"base64":         text,
					"json":           true,
					"tombstone":      flag,
				},
				"required":             []string{"headers", "offset", "partition", "timestamp", "topic"},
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

var GroupArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"group":  text,
		"topics": textList,
	},
	"required":             []string{"group", "topics"},
	"additionalProperties": false,
}

var GroupFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"group":   text,
		"state":   text,
		"members": count,
		"lag":     count,
		"partitions": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"topic":     text,
					"partition": count,
					"committed": count,
					"end":       count,
					"lag":       count,
				},
				"required":             []string{"end", "lag", "partition", "topic"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"group", "lag", "members", "partitions", "state"},
	"additionalProperties": false,
}

var PolicySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		readTopicsKey: textList,
		produceKey:    textList,
		groupsKey:     textList,
		readyKey:      textList,
	},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"bootstrap_servers": textList,
		"sasl_mechanism":    map[string]any{"type": "string", "enum": []string{mechPlain, mechSHA256, mechSHA512}},
		"username":          text,
		"tls":               flag,
		"ca_bundle":         text,
	},
	"required":             []string{"bootstrap_servers"},
	"additionalProperties": false,
}

type policy struct {
	reads    []string
	produces []string
	groups   []string
	ready    []string
}

type Driver struct {
	policy
	conn   *binding
	client *kgo.Client

	mu   sync.Mutex
	next int
	subs map[string]*subscription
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
			Name:       OpProduce,
			Kind:       protocol.KindAct,
			ArgsSchema: ProduceArgsSchema,
			FactSchema: ProduceFactSchema,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.key", "$.value", "$.headers"},
			SecretArgs: []string{"$.value", "$.headers"},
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
			Name:       OpGroup,
			Kind:       protocol.KindObserve,
			ArgsSchema: GroupArgsSchema,
			FactSchema: GroupFactSchema,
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
	d.policy = pol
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
	cl, err := kgo.NewClient(b.options(
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerLinger(0),
		kgo.RecordDeliveryTimeout(CallTimeout),
		kgo.ProducerBatchMaxBytes(MaxRecord+(64<<10)),
		kgo.ProducerBatchCompression(kgo.NoCompression()),
	)...)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s (%s)", b.scrub(err.Error()), ruleBinding)
	}
	d.conn, d.client = b, cl
	return nil
}

func parsePolicy(raw any) (policy, error) {
	if msgs := schema.Check(PolicySchema, raw); len(msgs) > 0 {
		return policy{}, fmt.Errorf("policy: %s; the kafka driver's policy is %s: [<topic>, ...], the topics kafka.subscribe may read, %s: [<topic>, ...], the topics kafka.produce may write to, %s: [<group>, ...], the consumer groups kafka.group_offsets may read, and %s: [<group>, ...], the consumer groups the ready check waits for (%s)", strings.Join(msgs, "; "), readTopicsKey, produceKey, groupsKey, readyKey, rulePolicy)
	}
	var pol struct {
		Reads    *[]string `json:"read_topics"`
		Produces *[]string `json:"produce_topics"`
		Groups   *[]string `json:"read_groups"`
		Ready    *[]string `json:"ready_groups"`
	}
	if err := protocol.Decode(raw, &pol); err != nil {
		return policy{}, fmt.Errorf("policy: %v (%s)", err, rulePolicy)
	}
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if pol.Reads == nil && pol.Produces == nil {
		bad("give %s, the topics steps may subscribe to, such as orders.created, %s, the topics they may produce to, or both", readTopicsKey, produceKey)
	}
	list := func(name, noun string, given *[]string, problem func(string) string) []string {
		if given == nil {
			return nil
		}
		switch {
		case len(*given) == 0:
			bad("%s is empty; list the %ss by name, or leave %s out", name, noun, name)
		case len(*given) > MaxPolicy:
			bad("%s has %d %ss; at most %d are allowed", name, len(*given), noun, MaxPolicy)
		}
		seen := map[string]int{}
		var out []string
		for i, t := range *given {
			at := fmt.Sprintf("%s[%d]", name, i)
			if why := problem(t); why != "" {
				bad("%s: %s %q %s", at, noun, t, why)
				continue
			}
			if j, dup := seen[t]; dup {
				bad("%s repeats %s[%d] (%s)", at, name, j, t)
				continue
			}
			seen[t] = i
			out = append(out, t)
		}
		return out
	}
	out := policy{
		reads:    list(readTopicsKey, "topic", pol.Reads, topicProblem),
		produces: list(produceKey, "topic", pol.Produces, topicProblem),
		groups:   list(groupsKey, "group", pol.Groups, groupProblem),
		ready:    list(readyKey, "group", pol.Ready, groupProblem),
	}
	if len(msgs) > 0 {
		return policy{}, fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rulePolicy)
	}
	return out, nil
}

func groupProblem(g string) string {
	switch {
	case g == "":
		return "is empty"
	case len(g) > MaxGroupName:
		return fmt.Sprintf("is longer than %d characters", MaxGroupName)
	}
	for _, r := range g {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return "may hold only letters, digits, ., _ and -, the characters the driver takes in a group name"
		}
	}
	return ""
}

func topicProblem(t string) string {
	switch {
	case t == "":
		return "is empty"
	case t == "." || t == "..":
		return "isn't a topic name Kafka accepts; name the application's topic"
	case len(t) > MaxTopicName:
		return fmt.Sprintf("is longer than %d characters, the most Kafka accepts", MaxTopicName)
	case strings.HasPrefix(t, "__"):
		return "starts with __, which marks Kafka's internal topics, such as __consumer_offsets; name the application's own topic"
	}
	for _, r := range t {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return "may hold only letters, digits, ., _ and -, as Kafka's topic names do"
		}
	}
	return ""
}

func readEntry(t string) string {
	return readTopicsKey + ": " + t
}

func produceEntry(t string) string {
	return produceKey + ": " + t
}

func groupEntry(g string) string {
	return groupsKey + ": " + g
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.reads)+len(d.produces)+len(d.groups))
	for _, t := range d.reads {
		out = append(out, protocol.PolicyEntry{Key: readEntry(t), Rule: rulePolicy, Use: "a kafka.subscribe or kafka.group_offsets that reads topic " + t})
	}
	for _, t := range d.produces {
		out = append(out, protocol.PolicyEntry{Key: produceEntry(t), Rule: rulePolicy, Use: "a kafka.produce that writes to topic " + t})
	}
	for _, g := range d.groups {
		out = append(out, protocol.PolicyEntry{Key: groupEntry(g), Rule: rulePolicy, Use: "a kafka.group_offsets that reads consumer group " + g})
	}
	return out
}

func has(list []string, t string) bool {
	for _, s := range list {
		if s == t {
			return true
		}
	}
	return false
}

func listText(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func (d *Driver) allTopics() []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range append(append([]string(nil), d.reads...), d.produces...) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	delete(d.subs, p.Handle)
	d.mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CauseInvalidRequest, "the kafka driver has no open subscription %q", p.Handle)
	}
	s.shut()
	return nil
}

func (d *Driver) Shutdown() {
	d.mu.Lock()
	all := make([]*subscription, 0, len(d.subs))
	for id, s := range d.subs {
		all = append(all, s)
		delete(d.subs, id)
	}
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Go(s.shut)
	}
	wg.Wait()
	if d.client != nil {
		d.client.Close()
	}
}

func callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, CallTimeout)
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	switch p.Op {
	case OpProduce, OpSubscribe, OpMessages, OpGroup:
	default:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
	}
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the kafka driver has no connection")
	}
	ctx, cancel := callContext(ctx)
	defer cancel()
	switch p.Op {
	case OpProduce:
		return d.produce(ctx, p, start)
	case OpSubscribe:
		return d.subscribe(ctx, p, start)
	case OpGroup:
		return d.groupOffsets(ctx, p, start)
	}
	return d.messages(p, start)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
