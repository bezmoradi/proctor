package redis

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/redis/go-redis/v9"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name         = "redis"
	OpKey        = "key"
	OpKeys       = "keys"
	OpSubscribe  = "subscribe"
	OpMessages   = "messages"
	MaxValue     = 64 << 10
	MaxKeys      = 1000
	MaxPatterns  = 64
	MaxChannels  = 16
	MaxOpen      = 16
	MaxMessages  = 10000
	MaxKept      = 12 << 20
	CallTimeout  = 10 * time.Second
	ReadyAttempt = 3 * time.Second
	ruleArgs     = "REDIS-01"
	ruleScope    = "REDIS-02"
	rulePolicy   = "REDIS-03"
	ruleBinding  = "REDIS-04"
	ruleReadOnly = "REDIS-05"
)

var (
	text     = map[string]any{"type": "string"}
	flag     = map[string]any{"type": "boolean"}
	count    = map[string]any{"type": "integer", "minimum": 0}
	whole    = map[string]any{"type": "integer"}
	textList = map[string]any{"type": "array", "items": text}
	Types    = []string{"none", "string", "hash", "list", "set", "zset"}
)

var KeyArgsSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"key": text},
	"required":             []string{"key"},
	"additionalProperties": false,
}

var KeysArgsSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"match": text},
	"required":             []string{"match"},
	"additionalProperties": false,
}

var SubscribeArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"channels": textList,
		"patterns": textList,
	},
	"additionalProperties": false,
}

var SubscribeFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"subscribed": flag,
		"channels":   textList,
		"patterns":   textList,
	},
	"required":             []string{"channels", "patterns", "subscribed"},
	"additionalProperties": false,
}

var MessagesArgsSchema = map[string]any{
	"type":                 []string{"object", "null"},
	"properties":           map[string]any{"text_contains": text},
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
					"channel": text,
					"pattern": text,
					"text":    text,
					"base64":  text,
					"json":    true,
				},
				"required":             []string{"channel"},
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

var KeyFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"exists":          flag,
		"type":            map[string]any{"type": "string", "enum": Types},
		"value":           true,
		"value_json":      true,
		"value_truncated": flag,
		"size":            count,
		"ttl_ms":          whole,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"exists", "overflow", "size", "ttl_ms", "type", "value", "value_truncated"},
	"additionalProperties": false,
}

var KeysFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           count,
		"keys":            textList,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"count", "keys", "overflow"},
	"additionalProperties": false,
}

var PolicySchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"keys": textList, "channels": textList},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"address": text,
		"sentinel": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"addresses": textList,
				"master":    text,
			},
			"required":             []string{"addresses", "master"},
			"additionalProperties": false,
		},
		"db":        map[string]any{"type": "integer", "minimum": 0, "maximum": 1 << 20},
		"username":  text,
		"tls":       flag,
		"ca_bundle": text,
	},
	"additionalProperties": false,
}

type pattern struct {
	text string
	g    glob
}

type Driver struct {
	patterns []pattern
	channels []pattern
	conn     *binding
	client   redis.UniversalClient

	mu   sync.Mutex
	next int
	subs map[string]*subscription
}

func New() *Driver {
	redis.SetLogger(quiet{})
	return &Driver{subs: map[string]*subscription{}}
}

type quiet struct{}

func (quiet) Printf(context.Context, string, ...any) {}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpKey,
			Kind:       protocol.KindObserve,
			ArgsSchema: KeyArgsSchema,
			FactSchema: KeyFactSchema,
			Credential: protocol.CredentialNone,
		}, {
			Name:       OpKeys,
			Kind:       protocol.KindObserve,
			ArgsSchema: KeysArgsSchema,
			FactSchema: KeysFactSchema,
			Credential: protocol.CredentialNone,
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
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	patterns, channels, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.patterns, d.channels = patterns, channels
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
	d.client = b.client()
	return nil
}

func parsePolicy(raw any) ([]pattern, []pattern, error) {
	if msgs := schema.Check(PolicySchema, raw); len(msgs) > 0 {
		return nil, nil, fmt.Errorf("policy: %s; the redis driver's policy is keys: [<pattern>, ...], the key patterns its steps may read, and channels: [<pattern>, ...], the channels they may subscribe to (%s)", strings.Join(msgs, "; "), rulePolicy)
	}
	var pol struct {
		Keys     *[]string `json:"keys"`
		Channels *[]string `json:"channels"`
	}
	if err := protocol.Decode(raw, &pol); err != nil {
		return nil, nil, fmt.Errorf("policy: %v (%s)", err, rulePolicy)
	}
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if pol.Keys == nil && pol.Channels == nil {
		bad("give keys, the key patterns the steps may read, such as session:*, channels, the channels they may subscribe to, such as orders.*, or both")
	}
	list := func(name string, given *[]string, example string) []pattern {
		if given == nil {
			return nil
		}
		switch {
		case len(*given) == 0:
			bad("%s is empty; list the patterns the steps may use, such as %s, or leave %s out", name, example, name)
		case len(*given) > MaxPatterns:
			bad("%s has %d patterns; at most %d are allowed", name, len(*given), MaxPatterns)
		}
		seen := map[string]int{}
		var out []pattern
		for i, k := range *given {
			at := fmt.Sprintf("%s[%d]", name, i)
			if why := patternProblem(k); why != "" {
				bad("%s: pattern %q %s", at, k, why)
				continue
			}
			if j, dup := seen[k]; dup {
				bad("%s repeats %s[%d] (%s)", at, name, j, k)
				continue
			}
			seen[k] = i
			g, err := parseGlob(k)
			if err != nil {
				bad("%s: pattern %q: %v", at, k, err)
				continue
			}
			out = append(out, pattern{text: k, g: g})
		}
		return out
	}
	keys := list("keys", pol.Keys, "session:*")
	channels := list("channels", pol.Channels, "orders.*")
	if len(msgs) > 0 {
		return nil, nil, fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rulePolicy)
	}
	return keys, channels, nil
}

func patternProblem(k string) string {
	switch {
	case k == "":
		return "is empty"
	case strings.ContainsFunc(k, unicode.IsControl):
		return "can't hold a newline or another control character"
	case len(k) > 1024:
		return "is longer than 1024 bytes"
	}
	return ""
}

func entryKey(p string) string {
	return "keys: " + p
}

func channelEntry(p string) string {
	return "channels: " + p
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.patterns)+len(d.channels))
	for _, p := range d.patterns {
		out = append(out, protocol.PolicyEntry{Key: entryKey(p.text), Rule: rulePolicy, Use: "a redis.key or redis.keys read of a key that matches " + p.text})
	}
	for _, p := range d.channels {
		out = append(out, protocol.PolicyEntry{Key: channelEntry(p.text), Rule: rulePolicy, Use: "a redis.subscribe of a channel or pattern inside " + p.text})
	}
	return out
}

func covering(list []pattern, g glob) []string {
	var out []string
	for _, p := range list {
		if g.within(p.g) {
			out = append(out, p.text)
		}
	}
	return out
}

func (d *Driver) covering(g glob) []string {
	return covering(d.patterns, g)
}

func allows(list []pattern, name string) bool {
	for _, p := range list {
		if p.g.match(name) {
			return true
		}
	}
	return false
}

func (d *Driver) allows(key string) bool {
	return allows(d.patterns, key)
}

func listText(list []pattern) string {
	if len(list) == 0 {
		return "none"
	}
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.text
	}
	return strings.Join(out, ", ")
}

func (d *Driver) policyText() string {
	return listText(d.patterns)
}

func (d *Driver) channelText() string {
	return listText(d.channels)
}

func (d *Driver) reach() string {
	switch {
	case len(d.channels) == 0:
		return "reads keys matching " + d.policyText()
	case len(d.patterns) == 0:
		return "subscribes to channels inside " + d.channelText()
	}
	return fmt.Sprintf("reads keys matching %s and subscribes to channels inside %s", d.policyText(), d.channelText())
}

func (d *Driver) mode(ctx context.Context) (string, error) {
	info, err := d.client.Do(ctx, "HELLO").Result()
	if msg, ok := serverError(err); ok && strings.HasPrefix(msg, "ERR unknown command") {
		text, err := d.client.Info(ctx, "server").Result()
		if err != nil {
			return "", err
		}
		_, after, _ := strings.Cut(text, "redis_mode:")
		mode, _, _ := strings.Cut(after, "\r\n")
		return mode, nil
	}
	if err != nil {
		return "", err
	}
	switch m := info.(type) {
	case map[any]any:
		mode, _ := m["mode"].(string)
		return mode, nil
	case []any:
		for i := 0; i+1 < len(m); i += 2 {
			if m[i] == "mode" {
				mode, _ := m[i+1].(string)
				return mode, nil
			}
		}
	}
	return "", fmt.Errorf("the server's answer to HELLO names no mode: %v", info)
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the redis driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyAttempt)
	defer cancel()
	mode, err := d.mode(ctx)
	if err != nil {
		e := d.conn.classify(ctx, err, "HELLO on "+d.conn.where())
		return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
	}
	if mode == "cluster" {
		return protocol.ReadyResult{Lasting: true, Detail: d.conn.where() + " is a node of a Redis Cluster, which holds only a part of the keys, so a read could miss one that is there; the redis driver reads a single server or a master found through Sentinel"}, nil
	}
	if err := d.client.Ping(ctx).Err(); err != nil {
		if msg, ok := serverError(err); ok && strings.HasPrefix(msg, "NOPERM") && strings.Contains(strings.ToLower(msg), "'ping'") {
			return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("%s answered PING with NOPERM: the user may not run PING, but the server is up and accepted the login; the driver %s", d.conn.where(), d.reach())}, nil
		}
		e := d.conn.classify(ctx, err, "PING on "+d.conn.where())
		return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("PING on %s answered PONG; the driver %s", d.conn.where(), d.reach())}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	d.mu.Lock()
	s, ok := d.subs[p.Handle]
	delete(d.subs, p.Handle)
	d.mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CauseInvalidRequest, "the redis driver has no open subscription %q", p.Handle)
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
		_ = d.client.Close()
	}
}

func callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, CallTimeout)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
